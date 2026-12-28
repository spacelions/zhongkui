package store

import (
	"context"
	"errors"
	"slices"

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

// View is what the database holds, read at one moment. I is the caller's type
// for an issue, which the read of the issues that it is handed returns.
type View[I any] struct {
	State
	// Issues are those of the followed projects that the read returns.
	Issues []I
}

// readWith reads the state inside tx, and through issues the issues of the
// followed projects; with none it reads no issue.
func (v *View[I]) readWith(
	ctx context.Context, tx bun.Tx, issues ProjectIssues[I],
) error {
	err := v.read(ctx, tx)
	if projects := v.projects(); err == nil && len(projects) > 0 {
		v.Issues, err = issues(ctx, tx, projects)
	}
	return err
}

// projects returns the IDs of the followed projects, each once.
func (v State) projects() []string {
	ids := make([]string, 0, len(v.Following))
	for _, f := range v.Following {
		ids = append(ids, f.Project)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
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

// ProjectIssues reads, inside db, the issues of projects.
type ProjectIssues[I any] func(
	ctx context.Context, db bun.IDB, projects []string,
) ([]I, error)

// NamedIssues reads, inside db, the issues of projects with identifier.
type NamedIssues[I any] func(
	ctx context.Context, db bun.IDB, projects []string, identifier string,
) ([]I, error)

// OpenPullRequests reads, inside db, the open pull requests of repositories.
type OpenPullRequests[P any] func(
	ctx context.Context, db bun.IDB, repositories []string,
) ([]P, error)

// OnePullRequest reads, inside db, one pull request, and whether it is kept.
type OnePullRequest[P any] func(
	ctx context.Context, db bun.IDB, repository string, number int,
) (P, bool, error)

// ReadList reads the state and, through issues, the followed projects' open
// issues and, through read, the followed repositories' open pull requests, in
// one read.
func ReadList[I, P any](
	ctx context.Context, s Store, issues ProjectIssues[I],
	read OpenPullRequests[P],
) (View[I], []P, error) {
	var view View[I]
	var pullRequests []P
	err := s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		names, err := followedRepositories(ctx, tx)
		if err == nil && len(names) > 0 {
			pullRequests, err = read(ctx, tx, names)
		}
		return errors.Join(view.readWith(ctx, tx, issues), err)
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
