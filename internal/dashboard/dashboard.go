// Package dashboard is the flow behind zk dashboard: it keeps the list of what
// zk follows, asks Linear for the open issues of its projects, keeps the
// answers in zk's database and hands back what the database then holds.
//
// zk follows a repository on GitHub together with Linear projects. An issue is
// open when its status type is not completed, canceled or duplicate, it is not
// archived, and its project is followed. A stored open issue that Linear no
// longer lists among the unfinished ones is asked for by its ID: it was
// finished, moved, archived or deleted. One that Linear no longer returns at
// all counts as archived or deleted since then. Nothing is ever cleared out.
//
// The database is one SQLite file, Library/Application Support/zk/zk.db below
// the user's home folder, in a folder that only the user can enter. Each
// answer of Linear is written in one transaction, so the database has all of
// it or nothing, and none is open while zk waits for Linear. When Linear
// gives no answer, nothing is written, and Look hands back what is stored and
// why. The key is chosen by keychain.Key and is never stored.
package dashboard

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/spacelions/zhongkui/internal/keychain"
	"github.com/spacelions/zhongkui/internal/linear"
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
type Followed struct {
	Repository string `json:"repository"`
	// Project is Linear's ID of the project, and Name its name.
	Project string `json:"project"`
	Name    string `json:"name"`
}

// answered is what the database keeps on the last answer of Linear.
type answered struct {
	Answered time.Time `json:"answered"`
}

// View is what zk dashboard shows.
type View struct {
	// Following is all that zk follows, in the order of the repositories.
	Following []Followed `json:"following"`
	// Linear says when Linear last answered.
	Linear answered `json:"linear"`
	// Issues are the open ones, the latest status change first.
	Issues []linear.Issue `json:"issues"`
	// One is the issue that was asked for by its ID, or nil.
	One *Stored `json:"-"`
	// Failure is why Linear gave no answer this time, or nil.
	Failure error `json:"-"`
}

// Stored is one stored issue.
type Stored struct {
	Issue linear.Issue `json:"issue"`
	// Left says why the issue is not in the list: finished, archived or
	// deleted, or not followed. It is "" for one that is in the list.
	Left string `json:"left"`
}

// projects returns the IDs of the followed projects, each once.
func (v View) projects() []string {
	ids := make([]string, 0, len(v.Following))
	for _, f := range v.Following {
		ids = append(ids, f.Project)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// Look asks Linear for the open issues of what zk follows, keeps the answers,
// and returns what the database then holds: the list or, when id is not "",
// the issue with that ID, whatever its case. When zk follows nothing, it asks
// Linear nothing. Only an error of zk's own, and Ctrl-C, are returned: when
// Linear gives no answer, the view says why.
func (f Flow) Look(ctx context.Context, id string) (view View, err error) {
	s, err := open(ctx, f.home)
	if err != nil {
		return View{}, err
	}
	defer func() { err = errors.Join(err, s.close()) }()
	before, err := read[View](ctx, s, viewQuery)
	if err != nil {
		return View{}, err
	}
	var failure error
	if len(before.Following) > 0 {
		failure, err = f.refresh(ctx, s, before.projects())
		if err != nil {
			return View{}, err
		}
	}
	view, err = shown(ctx, s, id)
	view.Failure = failure
	return view, err
}

// shown reads from s what Look returns.
func shown(ctx context.Context, s store, id string) (View, error) {
	view, err := read[View](ctx, s, viewQuery)
	if err != nil {
		return View{}, err
	}
	slices.SortFunc(view.Issues, func(a, b linear.Issue) int {
		return cmp.Or(
			b.Since().Compare(a.Since()),
			cmp.Compare(a.Identifier, b.Identifier),
		)
	})
	if id == "" {
		return view, nil
	}
	one, err := read[Stored](ctx, s, issueQuery, id)
	if errors.Is(err, sql.ErrNoRows) {
		return View{}, fmt.Errorf("zk's database has no issue %s", id)
	}
	view.One = &one
	return view, err
}

// refresh asks Linear about the open issues of projects and keeps the answers.
// When Linear gives no answer, nothing is written and failure says why.
func (f Flow) refresh(
	ctx context.Context, s store, projects []string,
) (failure, err error) {
	stored, err := read[[]linear.Issue](ctx, s, openQuery, document{projects})
	if err != nil {
		return nil, err
	}
	var changes []change
	key, failure := f.key(ctx)
	if failure == nil {
		changes, failure = f.ask(ctx, key, projects, stored)
	}
	// Ctrl-C is an error, not a failure of Linear.
	if ctx.Err() != nil {
		return nil, cmp.Or(failure, ctx.Err())
	}
	if failure != nil {
		return failure, nil
	}
	return nil, s.write(ctx, changes...)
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
// stored, the stored open ones, that are not among them. It returns the
// changes that keep the answers and their time.
func (f Flow) ask(
	ctx context.Context, key string, projects []string, stored []linear.Issue,
) ([]change, error) {
	at := time.Now()
	issues, err := f.linear.OpenIssues(ctx, key, projects)
	if err != nil {
		return nil, err
	}
	if left := without(stored, issues); len(left) > 0 {
		ids := make([]string, 0, len(left))
		for _, i := range left {
			ids = append(ids, i.ID)
		}
		again, err := f.linear.IssuesByID(ctx, key, ids...)
		if err != nil {
			return nil, err
		}
		issues = append(issues, again...)
		for _, gone := range without(left, again) {
			gone.ArchivedAt = at.UTC().Format(time.RFC3339)
			issues = append(issues, gone)
		}
	}
	return kept(issues, at), nil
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

// kept are the changes that keep an answer of Linear from the time at.
func kept(issues []linear.Issue, at time.Time) []change {
	changes := []change{{
		`replace into state values ('linear', ?)`,
		[]any{document{answered{at}}},
	}}
	for _, i := range issues {
		changes = append(changes, change{
			`replace into issues values (?, ?, ?, ?, ?)`,
			[]any{i.ID, i.Identifier, i.Project.ID, closed(i), document{i}},
		})
	}
	return changes
}
