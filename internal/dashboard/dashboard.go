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
// is stored and why. It only reads from both. The Linear key is chosen by
// keychain.Key and is never stored, and the GitHub client gets its own token.
package dashboard

import (
	"cmp"
	"context"
	"errors"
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

// Options is what New makes a Flow of.
type Options struct {
	Keychain keychain.Keychain
	Linear   linear.Client
	GitHub   github.Client
	// EnvKey is the value of LINEAR_API_KEY, which comes before the key in
	// Keychain.
	EnvKey string
	// Home is the value of HOME, below which the database is.
	Home string
}

// New returns a flow that asks Linear and GitHub as o says.
func New(o Options) Flow {
	return Flow{
		keychain: o.Keychain, linear: o.Linear, github: o.GitHub,
		envKey: o.EnvKey, home: o.Home,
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
// and Ctrl-C, are returned: when a service gives no answer, the view says why.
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
