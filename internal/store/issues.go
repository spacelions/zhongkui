package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// viewQuery reads all that the list is made of in one statement, so a zk that
// writes meanwhile cannot mix two states. A list inside the text needs its
// json, or it comes as a string.
const viewQuery = `
select json_object(
	'following', json((
		select json_group_array(json_object(
			'repository', repository, 'project', project, 'name', name
		) order by repository, name) from following)),
	'linear', json((select value from state where name = 'linear')),
	'issues', json((
		select json_group_array(json(issue)) from issues
		where closed = '' and project in (select project from following))))`

// issueQuery reads one issue by the ID that people use, and when the service
// last answered, also in one statement.
const issueQuery = `
select json_object(
	'linear', json((select value from state where name = 'linear')),
	'one', json_object('issue', json(issue), 'left', case
		when closed <> '' then closed
		when project in (select project from following) then ''
		else 'not followed' end))
from issues where identifier = ?`

// openQuery reads the stored open issues of the projects in a JSON list, the
// projects that zk does not follow yet included.
const openQuery = `
select json_group_array(json(issue)) from issues
where closed = '' and project in (select value from json_each(?))`

// Followed is a repository that zk follows, with one project of its issues.
type Followed struct {
	Repository string `json:"repository"`
	// Project is the service's ID of the project, and Name its name.
	Project string `json:"project"`
	Name    string `json:"name"`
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
	Following []Followed `json:"following"`
	// Linear says when Linear last answered.
	Linear answered `json:"linear"`
	// Issues are the open ones of the followed projects, in no set order.
	Issues []I `json:"issues"`
	// One is the issue that was asked for by its ID, or nil.
	One *Stored[I] `json:"one"`
}

// Stored is one stored issue.
type Stored[I any] struct {
	Issue I `json:"issue"`
	// Left says why the issue is not among the open ones of what zk follows:
	// the Closed that it was kept with, or else "not followed". It is "" for
	// one that is among them.
	Left string `json:"left"`
}

// ReadView returns what zk follows, its open issues, and when the service last
// answered.
func ReadView[I any](ctx context.Context, s Store) (View[I], error) {
	return read[View[I]](ctx, s, viewQuery)
}

// ReadIssue returns, in One, the issue with the ID that people use, whatever
// its case, and when the service last answered. An ID that the database does
// not have is an error.
func ReadIssue[I any](
	ctx context.Context, s Store, id string,
) (View[I], error) {
	view, err := read[View[I]](ctx, s, issueQuery, id)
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
	return read[[]I](ctx, s, openQuery, document{projects})
}

// Keep writes issues as the service answered them at the time at.
func (s Store) Keep(
	ctx context.Context, issues []Issue, at time.Time,
) error {
	return s.write(ctx, kept(issues, at)...)
}

// Follow makes following all that zk follows of repository, and in the same
// transaction keeps issues as the service answered them at the time at.
func (s Store) Follow(
	ctx context.Context, repository string, following []Followed,
	issues []Issue, at time.Time,
) error {
	changes := append(kept(issues, at), unfollow(repository))
	for _, f := range following {
		changes = append(changes, change{
			`insert into following values (?, ?, ?)`,
			[]any{f.Repository, f.Project, f.Name},
		})
	}
	return s.write(ctx, changes...)
}

// Unfollow ends following repository. What is stored on its issues stays.
func (s Store) Unfollow(ctx context.Context, repository string) error {
	return s.write(ctx, unfollow(repository))
}

// unfollow is the change that ends following a repository.
func unfollow(repository string) change {
	return change{
		`delete from following where repository = ?`, []any{repository},
	}
}

// kept are the changes that keep an answer of a service from the time at.
func kept(issues []Issue, at time.Time) []change {
	changes := []change{{
		`replace into state values ('linear', ?)`,
		[]any{document{answered{at}}},
	}}
	for _, i := range issues {
		changes = append(changes, change{
			`replace into issues values (?, ?, ?, ?, ?)`,
			[]any{i.ID, i.Identifier, i.Project, i.Closed, document{i.Answer}},
		})
	}
	return changes
}
