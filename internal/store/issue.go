package store

import (
	"context"
	"errors"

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
	State
	// Issues are the open ones of the followed projects, in no set order.
	Issues []I
}

// readOpen reads the state and the open issues inside tx.
func (v *View[I]) readOpen(ctx context.Context, tx bun.Tx) error {
	var texts []string
	err := tx.NewSelect().Model((*issueRow)(nil)).Column("issue").
		Where("closed = ''").
		Where("project in (?)", followedProjects(tx)).
		Scan(ctx, &texts)
	issues, broken := decoded[I](texts)
	v.Issues = issues
	return errors.Join(v.read(ctx, tx), err, broken)
}

// followedProjects is the query for the projects that zk follows.
func followedProjects(tx bun.Tx) *bun.SelectQuery {
	return tx.NewSelect().Model((*Followed)(nil)).Column("project")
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

// ReadIssues returns the stored issues with these IDs, open or not. With no ID
// it does not ask the database.
func ReadIssues[I any](
	ctx context.Context, s Store, ids []string,
) ([]I, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var issues []I
	err := s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		var texts []string
		err := tx.NewSelect().Model((*issueRow)(nil)).Column("issue").
			Where("id in (?)", bun.List(ids)).
			Scan(ctx, &texts)
		var broken error
		issues, broken = decoded[I](texts)
		return errors.Join(err, broken)
	})
	return issues, err
}

// ReadIssuesByIdentifier returns the stored issues with identifier, whatever
// its case, in the followed projects, open or not. With an empty identifier it
// does not ask the database.
func ReadIssuesByIdentifier[I any](
	ctx context.Context, s Store, identifier string,
) ([]I, error) {
	if identifier == "" {
		return nil, nil
	}
	var issues []I
	err := s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		var texts []string
		err := tx.NewSelect().Model((*issueRow)(nil)).Column("issue").
			Where("identifier = ?", identifier).
			Where("project in (?)", followedProjects(tx)).
			Order("id").
			Scan(ctx, &texts)
		var broken error
		issues, broken = decoded[I](texts)
		return errors.Join(err, broken)
	})
	return issues, err
}

// Answer is what a service answered, to keep.
type Answer struct{ statements []statement }

// IssueAnswer is an answer on issues.
func IssueAnswer(issues []Issue) Answer {
	return Answer{kept(issues)}
}

// PullRequestAnswer is an answer on pull requests.
func PullRequestAnswer(pullRequests []PullRequest) Answer {
	return Answer{keptPullRequests(pullRequests)}
}

// Follow makes following all that zk follows of repository.
func (s Store) Follow(
	ctx context.Context, repository string, following []Followed,
) error {
	statements := []statement{unfollow(repository)}
	for _, f := range following {
		statements = append(statements, does(queries.NewInsert().Model(&f)))
	}
	return s.write(ctx, statements...)
}

// Unfollow ends following repository. What is stored on its issues stays.
func (s Store) Unfollow(ctx context.Context, repository string) error {
	return s.write(ctx, unfollow(repository))
}

// unfollow is the statement that ends following a repository.
func unfollow(repository string) statement {
	return does(queries.NewDelete().Model((*Followed)(nil)).
		Where("repository = ?", repository))
}

// kept are the statements that keep an answer on issues. A row that would stay
// the same is left alone, since all open issues come every few minutes.
func kept(issues []Issue) []statement {
	statements := make([]statement, 0, len(issues))
	for _, i := range issues {
		row := issueRow{
			ID: i.ID, Identifier: i.Identifier, Project: i.Project,
			Closed: i.Closed, Issue: document{i.Answer},
		}
		statements = append(statements, does(queries.NewInsert().Model(&row).
			On("CONFLICT (id) DO UPDATE").
			Where("issue_row.identifier <> excluded.identifier "+
				"or issue_row.project <> excluded.project "+
				"or issue_row.closed <> excluded.closed "+
				"or issue_row.issue <> excluded.issue")))
	}
	return statements
}
