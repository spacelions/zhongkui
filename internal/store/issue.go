package store

import (
	"context"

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

// Read runs read in one read transaction.
func (s Store) Read(
	ctx context.Context, read func(context.Context, bun.IDB) error,
) error {
	return s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		return read(ctx, tx)
	})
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
