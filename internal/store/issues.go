package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
)

// Followed is a repository that zk follows, with one project of its issues.
type Followed struct {
	bun.BaseModel `bun:"table:following" json:"-"`

	Repository string `json:"repository"`
	// Project is the service's ID of the project, and Name its name.
	Project string `json:"project"`
	Name    string `json:"name"`
}

// issueRow is a row of the table issues.
type issueRow struct {
	bun.BaseModel `bun:"table:issues"`

	ID         string `bun:",pk"`
	Identifier string
	Project    string
	Closed     string
	Issue      document
}

// stateRow is a row of the table state.
type stateRow struct {
	bun.BaseModel `bun:"table:state"`

	Name  string `bun:",pk"`
	Value document
}

// answered is what the database keeps on the last answer of a service.
type answered struct {
	Answered time.Time `json:"answered"`
}

// Issue is an issue to keep: what the database looks it up by, and beside that
// what the service answered, whole.
type Issue struct {
	// ID is the service's own ID, and Identifier the one that people use.
	ID         string
	Identifier string
	// Project is the service's ID of the issue's project.
	Project string
	// Closed says why the issue is not an open one any more, or is "".
	Closed string
	// Answer is kept as JSON.
	Answer any
}

// View is what the database holds, read at one moment. I is the caller's type
// for an issue: what was kept as its Answer is decoded into it.
type View[I any] struct {
	// Following is all that zk follows, in the order of the repositories.
	Following []Followed
	// Linear says when Linear last answered, about issues, and GitHub when
	// GitHub did, about pull requests.
	Linear answered
	GitHub answered
	// Issues are the open ones of the followed projects, in no set order.
	Issues []I
	// One is the issue that was asked for by its ID, or nil.
	One *Stored[I]
}

// Stored is one stored issue.
type Stored[I any] struct {
	Issue I
	// Left says why the issue is not among the open ones of what zk follows:
	// the Closed that it was kept with, or else "not followed". It is "" for
	// one that is among them.
	Left string
}

// ReadView returns what zk follows, its open issues, and when the service last
// answered.
func ReadView[I any](ctx context.Context, s Store) (View[I], error) {
	var view View[I]
	err := s.reading(ctx, view.readOpen)
	return view, err
}

// readOpen reads what ReadView returns.
func (v *View[I]) readOpen(ctx context.Context, tx bun.Tx) error {
	var texts []string
	err := tx.NewSelect().Model((*issueRow)(nil)).Column("issue").
		Where("closed = ''").
		Where("project in (?)", followedProjects(tx)).
		Scan(ctx, &texts)
	issues, broken := decoded[I](texts)
	v.Issues = issues
	return errors.Join(v.readAlways(ctx, tx), err, broken)
}

// readAlways reads what every view holds: what zk follows, and when each
// service last answered.
func (v *View[I]) readAlways(ctx context.Context, tx bun.Tx) error {
	err := tx.NewSelect().Model(&v.Following).
		Order("repository", "name").Scan(ctx)
	return errors.Join(err,
		readAnswered(ctx, tx, "linear", &v.Linear),
		readAnswered(ctx, tx, "github", &v.GitHub))
}

// readAnswered reads into last what is kept on the last answer of service,
// and leaves it as it is when there is none yet.
func readAnswered(
	ctx context.Context, tx bun.Tx, service string, last *answered,
) error {
	var texts []string
	err := tx.NewSelect().Model((*stateRow)(nil)).Column("value").
		Where("name = ?", service).Scan(ctx, &texts)
	answers, broken := decoded[answered](texts)
	for _, a := range answers {
		*last = a
	}
	return errors.Join(err, broken)
}

// followedProjects is the query for the projects that zk follows.
func followedProjects(tx bun.Tx) *bun.SelectQuery {
	return tx.NewSelect().Model((*Followed)(nil)).Column("project")
}

// ReadIssue returns, in One, the issue with the ID that people use, whatever
// its case, and when the service last answered. An ID that the database does
// not have is an error.
func ReadIssue[I any](
	ctx context.Context, s Store, id string,
) (View[I], error) {
	var view View[I]
	err := s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		var row struct{ Issue, Gone string }
		err := tx.NewSelect().Model((*issueRow)(nil)).Column("issue").
			ColumnExpr("case when closed <> '' then closed "+
				"when project in (?) then '' else 'not followed' end as gone",
				followedProjects(tx)).
			Where("identifier = ?", id).Limit(1).Scan(ctx, &row)
		if err != nil {
			return err
		}
		view.One = &Stored[I]{Left: row.Gone}
		return errors.Join(view.readAlways(ctx, tx),
			json.Unmarshal([]byte(row.Issue), &view.One.Issue))
	})
	if errors.Is(err, sql.ErrNoRows) {
		return view, fmt.Errorf("zk's database has no issue %s", id)
	}
	return view, err
}

// ReadOpenIssues returns the stored open issues of the projects with these IDs,
// followed or not.
func ReadOpenIssues[I any](
	ctx context.Context, s Store, projects []string,
) ([]I, error) {
	var issues []I
	err := s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		var texts []string
		err := tx.NewSelect().Model((*issueRow)(nil)).Column("issue").
			Where("closed = ''").
			Where("project in (?)", bun.List(projects)).
			Scan(ctx, &texts)
		var broken error
		issues, broken = decoded[I](texts)
		return errors.Join(err, broken)
	})
	return issues, err
}

// Keep writes issues as the service answered them at the time at.
func (s Store) Keep(
	ctx context.Context, issues []Issue, at time.Time,
) error {
	return s.write(ctx, kept(issues, at)...)
}

// Answer is what a service answered, to keep.
type Answer struct{ changes []change }

// IssueAnswer is the answer on issues from the time at.
func IssueAnswer(issues []Issue, at time.Time) Answer {
	return Answer{kept(issues, at)}
}

// PullRequestAnswer is the answer on pull requests from the time at.
func PullRequestAnswer(pulls []PullRequest, at time.Time) Answer {
	return Answer{keptPullRequests(pulls, at)}
}

// Follow makes following all that zk follows of repository, and in the same
// transaction keeps answers.
func (s Store) Follow(
	ctx context.Context, repository string, following []Followed,
	answers ...Answer,
) error {
	var changes []change
	for _, a := range answers {
		changes = append(changes, a.changes...)
	}
	changes = append(changes, unfollow(repository))
	for _, f := range following {
		changes = append(changes, does(queries.NewInsert().Model(&f)))
	}
	return s.write(ctx, changes...)
}

// Unfollow ends following repository. What is stored on its issues stays.
func (s Store) Unfollow(ctx context.Context, repository string) error {
	return s.write(ctx, unfollow(repository))
}

// unfollow is the change that ends following a repository.
func unfollow(repository string) change {
	return does(queries.NewDelete().Model((*Followed)(nil)).
		Where("repository = ?", repository))
}

// answeredChange is the change that keeps when service last answered.
func answeredChange(service string, at time.Time) change {
	return does(queries.NewInsert().Replace().
		Model(&stateRow{Name: service, Value: document{answered{at}}}))
}

// kept are the changes that keep an answer on issues from the time at.
func kept(issues []Issue, at time.Time) []change {
	changes := []change{answeredChange("linear", at)}
	for _, i := range issues {
		row := issueRow{
			ID: i.ID, Identifier: i.Identifier, Project: i.Project,
			Closed: i.Closed, Issue: document{i.Answer},
		}
		changes = append(changes,
			does(queries.NewInsert().Replace().Model(&row)))
	}
	return changes
}
