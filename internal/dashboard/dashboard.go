// Package dashboard is the flow behind zk dashboard: it keeps the list of what
// zk follows, asks Linear for the open issues of its projects, hands the
// answers to zk's database, internal/store, and returns what that then holds.
//
// zk follows a repository on GitHub together with Linear projects. An issue is
// open when its status type is not completed, canceled or duplicate, it is not
// archived, and its project is followed. A stored open issue that Linear no
// longer lists among the unfinished ones is asked for by its ID: it was
// finished, moved, archived or deleted. One that Linear no longer returns at
// all counts as archived or deleted since then.
//
// Each answer of Linear is written at once, and no write is under way while zk
// waits for Linear. When Linear gives no answer, nothing is written, and Look
// hands back what is stored and why. The key is chosen by keychain.Key and is
// never stored.
package dashboard

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/spacelions/zhongkui/internal/keychain"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
)

// Flow runs zk dashboard. Use New; the zero value can do nothing.
type Flow struct {
	keychain keychain.Keychain
	linear   linear.Client
	// envKey is the value of LINEAR_API_KEY, and home that of HOME.
	envKey string
	home   string
}

// New returns a flow that asks client with the key in envKey, the value of
// LINEAR_API_KEY, or else the one in kc, and keeps its database below home.
func New(
	kc keychain.Keychain, client linear.Client, envKey, home string,
) Flow {
	return Flow{keychain: kc, linear: client, envKey: envKey, home: home}
}

// Followed is a repository that zk follows, with one Linear project.
type Followed = store.Followed

// Stored is one stored issue.
type Stored = store.Stored[linear.Issue]

// View is what zk dashboard shows. Its issues come with the latest status
// change first.
type View struct {
	store.View[linear.Issue]
	// Failure is why Linear gave no answer this time, or nil.
	Failure error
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

// Look asks Linear for the open issues of what zk follows, keeps the answers,
// and returns what the database then holds: the list or, when id is not "",
// the issue with that ID, whatever its case. When zk follows nothing, it asks
// Linear nothing. Only an error of zk's own, and Ctrl-C, are returned: when
// Linear gives no answer, the view says why. An error in reading what to show
// then says it too, since an unknown ID may be of an issue not fetched yet.
func (f Flow) Look(ctx context.Context, id string) (view View, err error) {
	s, err := store.Open(ctx, f.home)
	if err != nil {
		return View{}, err
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	before, err := store.ReadView[linear.Issue](ctx, s)
	if err != nil {
		return View{}, err
	}
	var failure error
	if len(before.Following) > 0 {
		failure, err = f.refresh(ctx, s, before)
		if err != nil {
			return View{}, err
		}
	}
	view.View, err = shown(ctx, s, id)
	if err != nil && failure != nil {
		err = fmt.Errorf("%w; Linear gave no answer: %w", err, failure)
	}
	view.Failure = failure
	return view, err
}

// shown reads from s what Look returns.
func shown(
	ctx context.Context, s store.Store, id string,
) (store.View[linear.Issue], error) {
	if id != "" {
		return store.ReadIssue[linear.Issue](ctx, s, id)
	}
	view, err := store.ReadView[linear.Issue](ctx, s)
	slices.SortFunc(view.Issues, func(a, b linear.Issue) int {
		return cmp.Or(
			b.Since().Compare(a.Since()),
			cmp.Compare(a.Identifier, b.Identifier),
		)
	})
	return view, err
}

// refresh asks Linear about the open issues of what stored follows, and keeps
// the answers. When Linear gives no answer, nothing is written and failure
// says why.
func (f Flow) refresh(
	ctx context.Context, s store.Store, stored store.View[linear.Issue],
) (failure, err error) {
	var issues []linear.Issue
	var at time.Time
	key, failure := f.key(ctx)
	if failure == nil {
		issues, at, failure = f.ask(
			ctx, key, projects(stored.Following), stored.Issues,
		)
	}
	// Ctrl-C is an error, not a failure of Linear.
	if ctx.Err() != nil {
		return nil, cmp.Or(failure, ctx.Err())
	}
	if failure != nil {
		return failure, nil
	}
	return nil, s.Keep(ctx, toKeep(issues), at)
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
	if left := without(stored, issues); len(left) > 0 {
		ids := make([]string, 0, len(left))
		for _, i := range left {
			ids = append(ids, i.ID)
		}
		again, err := f.linear.IssuesByID(ctx, key, ids...)
		if err != nil {
			return nil, at, err
		}
		issues = append(issues, again...)
		for _, gone := range without(left, again) {
			gone.ArchivedAt = at.UTC().Format(time.RFC3339)
			issues = append(issues, gone)
		}
	}
	return issues, at, nil
}

// without returns the issues of a that are not among those of b.
func without(a, b []linear.Issue) []linear.Issue {
	there := map[string]bool{}
	for _, i := range b {
		there[i.ID] = true
	}
	var rest []linear.Issue
	for _, i := range a {
		if !there[i.ID] {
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
