// Package dashboard is the flow behind zk dashboard: it keeps the list of what
// zk follows, asks Linear for the open issues of its projects and GitHub for
// the open pull requests of its repositories, hands the answers to zk's
// database, internal/store, and returns what that then holds.
//
// zk follows a repository on GitHub together with Linear projects. An issue is
// open when its status type is not completed, canceled or duplicate, it is not
// archived, and its project is followed. A stored open issue that Linear no
// longer lists among the unfinished ones is asked for by its ID: it was
// finished, moved, archived or deleted. One that Linear no longer returns at
// all counts as archived or deleted since then. A pull request is open when
// its state is OPEN and its repository is followed, and a stored open one that
// GitHub no longer lists is asked for by its ID in the same way.
//
// Linear and GitHub are asked at the same time. Each answer is written in a
// transaction of its own, and no write is under way while zk waits. When a
// service gives no answer, nothing of it is written, and Look hands back what
// is stored and why. A redirect is different: the clients follow none, and
// Look returns it as an error, after writing what the other service answered.
// It only reads from both. The Linear key is chosen by keychain.Key and is
// never stored, and the GitHub client gets its own token.
package dashboard

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/keychain"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
)

// Flow runs zk dashboard. Use New; the zero value can do nothing.
type Flow struct {
	keychain keychain.Keychain
	linear   linear.Client
	github   github.Client
	// envKey is the value of LINEAR_API_KEY, and home that of HOME.
	envKey string
	home   string
}

// New returns a flow that asks linearClient with the key in envKey, the value
// of LINEAR_API_KEY, or else the one in kc, asks githubClient, and keeps its
// database below home.
func New(
	kc keychain.Keychain, linearClient linear.Client,
	githubClient github.Client, envKey, home string,
) Flow {
	return Flow{
		keychain: kc, linear: linearClient, github: githubClient,
		envKey: envKey, home: home,
	}
}

// Followed is a repository that zk follows, with one Linear project.
type Followed = store.Followed

// View is what zk dashboard shows. Its issues come with the latest status
// change first, and its pull requests with the latest update first.
type View struct {
	store.View[linear.Issue]
	// PullRequests are the open ones of the followed repositories.
	PullRequests []PullRequest
	// LinearFailure is why Linear gave no answer this time, or nil, and
	// GitHubFailure the same for GitHub.
	LinearFailure, GitHubFailure error
}

// answer is what a service answered: the rows to write and when it was asked,
// or why it gave no answer.
type answer[T any] struct {
	rows    []T
	at      time.Time
	failure error
}

// atOnce runs one and other at the same time, and waits for both.
func atOnce(one, other func()) {
	var wg sync.WaitGroup
	wg.Go(one)
	wg.Go(other)
	wg.Wait()
}

// projects returns the IDs of the projects in following, each once.
func projects(following []Followed) []string {
	ids := make([]string, 0, len(following))
	for _, f := range following {
		ids = append(ids, f.Project)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// Look asks Linear for the open issues and GitHub for the open pull requests
// of what zk follows, keeps the answers, and returns what the database then
// holds. When zk follows nothing, it asks nothing. Only an error of zk's own,
// Ctrl-C and a redirect are returned: when a service gives no answer, the view
// says why.
func (f Flow) Look(ctx context.Context) (view View, err error) {
	s, err := store.Open(ctx, f.home)
	if err != nil {
		return View{}, err
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	before, pullRequests, err := store.ReadList[linear.Issue, PullRequest](ctx, s)
	if err != nil {
		return View{}, err
	}
	var linearFailure, githubFailure error
	if len(before.Following) > 0 {
		linearFailure, githubFailure, err = f.refresh(ctx, s, before, pullRequests)
		if err != nil {
			return View{}, err
		}
	}
	view, err = shown(ctx, s)
	view.LinearFailure, view.GitHubFailure = linearFailure, githubFailure
	return view, err
}

// shown reads from s what Look returns.
func shown(ctx context.Context, s store.Store) (View, error) {
	view, pullRequests, err := store.ReadList[linear.Issue, PullRequest](ctx, s)
	slices.SortFunc(view.Issues, func(a, b linear.Issue) int {
		return cmp.Or(
			b.Since().Compare(a.Since()),
			cmp.Compare(a.Identifier, b.Identifier),
		)
	})
	slices.SortFunc(pullRequests, func(a, b PullRequest) int {
		return cmp.Or(
			b.UpdatedAt.Compare(a.UpdatedAt),
			cmp.Compare(
				a.Repository.NameWithOwner, b.Repository.NameWithOwner,
			),
			cmp.Compare(a.Number, b.Number),
		)
	})
	return View{View: view, PullRequests: pullRequests}, err
}

// refresh asks Linear and GitHub about what stored follows, at the same time,
// and keeps what each answers. When one gives no answer, nothing of it is
// written and its failure says why.
func (f Flow) refresh(
	ctx context.Context, s store.Store, stored store.View[linear.Issue],
	pullRequests []PullRequest,
) (linearFailure, githubFailure, err error) {
	var issues answer[store.Issue]
	var answered answer[store.PullRequest]
	atOnce(func() {
		issues = f.lookLinear(ctx, projects(stored.Following), stored.Issues)
	}, func() {
		answered = f.lookGitHub(ctx, repositories(stored.Following), pullRequests)
	})
	// Ctrl-C is an error, not a failure of a service.
	if ctx.Err() != nil {
		return nil, nil, cmp.Or(issues.failure, answered.failure, ctx.Err())
	}
	if issues.failure == nil {
		err = s.Keep(ctx, issues.rows, issues.at)
	}
	if err == nil && answered.failure == nil {
		err = s.KeepPullRequests(ctx, answered.rows, answered.at)
	}
	err = cmp.Or(err, redirected(issues.failure, answered.failure))
	return issues.failure, answered.failure, err
}

// redirected returns the failure that is a redirect, which stops zk, or nil.
func redirected(linearFailure, githubFailure error) error {
	if errors.Is(linearFailure, linear.ErrRedirect) {
		return linearFailure
	}
	if errors.Is(githubFailure, github.ErrRedirect) {
		return githubFailure
	}
	return nil
}

// lookLinear asks Linear about the open issues of projects, of which stored
// are the stored open ones, with the key that zk uses.
func (f Flow) lookLinear(
	ctx context.Context, projects []string, stored []linear.Issue,
) answer[store.Issue] {
	key, err := f.key(ctx)
	if err != nil {
		return answer[store.Issue]{failure: err}
	}
	return toWrite(f.ask(ctx, key, projects, stored))
}

// toWrite is what ask returned as an answer of Linear.
func toWrite(
	issues []linear.Issue, at time.Time, failure error,
) answer[store.Issue] {
	return answer[store.Issue]{rows: toKeep(issues), at: at, failure: failure}
}

// key returns the Linear key that zk uses.
func (f Flow) key(ctx context.Context) (string, error) {
	key, _, err := f.keychain.Key(ctx, keychain.Linear, f.envKey)
	if errors.Is(err, keychain.ErrNotFound) {
		return "", errors.New("no Linear key: LINEAR_API_KEY is not set, " +
			"and the keychain holds none; see zk auth login --help")
	}
	if err != nil {
		return "", fmt.Errorf(
			"reading the Linear key from the keychain: %w", err,
		)
	}
	return key, nil
}

// ask asks Linear for the open issues of projects, and by ID for those of
// stored, the stored open ones, that are not among them. It returns the issues
// in the answers, and when it asked.
func (f Flow) ask(
	ctx context.Context, key string, projects []string, stored []linear.Issue,
) ([]linear.Issue, time.Time, error) {
	at := time.Now()
	issues, err := f.linear.OpenIssues(ctx, key, projects)
	if err != nil {
		return nil, at, err
	}
	id := func(i linear.Issue) string { return i.ID }
	if left := without(stored, issues, id); len(left) > 0 {
		ids := make([]string, 0, len(left))
		for _, i := range left {
			ids = append(ids, i.ID)
		}
		again, err := f.linear.IssuesByID(ctx, key, ids...)
		if err != nil {
			return nil, at, err
		}
		issues = append(issues, again...)
		for _, gone := range without(left, again, id) {
			gone.ArchivedAt = at.UTC().Format(time.RFC3339)
			issues = append(issues, gone)
		}
	}
	return issues, at, nil
}

// without returns those of a whose ID, which id gives, none of b has.
func without[T any](a, b []T, id func(T) string) []T {
	there := map[string]bool{}
	for _, i := range b {
		there[id(i)] = true
	}
	var rest []T
	for _, i := range a {
		if !there[id(i)] {
			rest = append(rest, i)
		}
	}
	return rest
}

// closed says why an issue is not an open one any more, or "".
func closed(issue linear.Issue) string {
	switch issue.State.Type {
	case "completed", "canceled", "duplicate":
		return "finished"
	}
	if issue.ArchivedAt != "" {
		return "archived or deleted"
	}
	return ""
}

// toKeep returns issues as the database takes them.
func toKeep(issues []linear.Issue) []store.Issue {
	keep := make([]store.Issue, 0, len(issues))
	for _, i := range issues {
		keep = append(keep, store.Issue{
			ID: i.ID, Identifier: i.Identifier, Project: i.Project.ID,
			Closed: closed(i), Answer: i,
		})
	}
	return keep
}
