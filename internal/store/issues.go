package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/spacelions/zhongkui/internal/linear"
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

// issueQuery reads one issue by the ID that people use, and when Linear last
// answered, also in one statement.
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

// View is what the database holds, read at one moment.
type View struct {
	// Following is all that zk follows, in the order of the repositories.
	Following []Followed `json:"following"`
	// Linear says when Linear last answered.
	Linear answered `json:"linear"`
	// Issues are the open ones of the followed projects, in no set order.
	Issues []linear.Issue `json:"issues"`
	// One is the issue that was asked for by its ID, or nil.
	One *Stored `json:"one"`
}

// Stored is one stored issue.
type Stored struct {
	Issue linear.Issue `json:"issue"`
	// Left says why the issue is not among the open ones of what zk follows:
	// finished, archived or deleted, or not followed. It is "" for one that is.
	Left string `json:"left"`
}

// View returns what zk follows, its open issues, and when Linear last
// answered.
func (s Store) View(ctx context.Context) (View, error) {
	return read[View](ctx, s, viewQuery)
}

// Issue returns, in One, the issue with the ID that people use, whatever its
// case, and when Linear last answered. An ID that the database does not have is
// an error.
func (s Store) Issue(ctx context.Context, id string) (View, error) {
	view, err := read[View](ctx, s, issueQuery, id)
	if errors.Is(err, sql.ErrNoRows) {
		return View{}, fmt.Errorf("zk's database has no issue %s", id)
	}
	return view, err
}

// OpenIssues returns the stored open issues of the projects with these IDs,
// followed or not.
func (s Store) OpenIssues(
	ctx context.Context, projects []string,
) ([]linear.Issue, error) {
	return read[[]linear.Issue](ctx, s, openQuery, document{projects})
}

// Keep writes issues as Linear answered them at the time at.
func (s Store) Keep(
	ctx context.Context, issues []linear.Issue, at time.Time,
) error {
	return s.write(ctx, kept(issues, at)...)
}

// Follow makes following all that zk follows of repository, and in the same
// transaction keeps issues as Linear answered them at the time at.
func (s Store) Follow(
	ctx context.Context, repository string, following []Followed,
	issues []linear.Issue, at time.Time,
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
