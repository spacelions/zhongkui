package store

import (
	"context"
	"errors"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/schema"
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

// Issue is an issue to keep: what the database polls it up by, and beside that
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

// Write is what KeepPoll writes in the same transaction as the poll record,
// so that a poll and what it brought are kept together or not at all.
type Write struct{ statements []statement }

// Does is a write that runs these queries, built with Queries.
func Does(queries ...schema.QueryAppender) Write {
	statements := make([]statement, 0, len(queries))
	for _, q := range queries {
		statements = append(statements, does(q))
	}
	return Write{statements: statements}
}

// IssueWrite is the write that keeps these issues.
func IssueWrite(issues []Issue) Write {
	return Write{statements: kept(issues)}
}

// OpenPullRequests reads, inside db, the open pull requests of repositories.
type OpenPullRequests[P any] func(
	ctx context.Context, db bun.IDB, repositories []string,
) ([]P, error)

// OnePullRequest reads, inside db, one pull request, and whether it is kept.
type OnePullRequest[P any] func(
	ctx context.Context, db bun.IDB, repository string, number int,
) (P, bool, error)

// ReadList reads the state, the followed projects' open issues and, through
// read, the followed repositories' open pull requests, in one read.
func ReadList[I, P any](
	ctx context.Context, s Store, read OpenPullRequests[P],
) (View[I], []P, error) {
	var view View[I]
	var pullRequests []P
	err := s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		names, err := followedRepositories(ctx, tx)
		if err == nil && len(names) > 0 {
			pullRequests, err = read(ctx, tx, names)
		}
		return errors.Join(view.readOpen(ctx, tx), err)
	})
	return view, pullRequests, err
}

// Read runs read in one read transaction.
func (s Store) Read(
	ctx context.Context, read func(context.Context, bun.IDB) error,
) error {
	return s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		return read(ctx, tx)
	})
}

// followedRepositories returns the followed repositories, each once.
func followedRepositories(ctx context.Context, tx bun.Tx) ([]string, error) {
	var names []string
	err := tx.NewSelect().Model((*Followed)(nil)).Distinct().
		Column("repository").Where("repository is not null").
		Order("repository").Scan(ctx, &names)
	return names, err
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

// kept are the statements that keep issues. A row that would stay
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
