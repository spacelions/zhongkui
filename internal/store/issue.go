package store

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/store/tables"
)

// Followed is a repository that zk follows, with one project of its issues.
type Followed struct {
	Repository string `json:"repository"`
	// Project is the service's ID of the project, and Name its name.
	Project string `json:"project"`
	Name    string `json:"name"`
}

// followedRow is a row of the table following.
type followedRow struct {
	bun.BaseModel `bun:"table:following"`
	Followed
}

// Tx is the transaction that a read of the storage rooms runs in.
type Tx = tables.Tx

// Write is what Keep runs in one transaction with other writes, so that they
// are kept together or not at all.
type Write = tables.Write

// Read runs read in one read transaction. Only the storage rooms read
// through it.
func (s Store) Read(
	ctx context.Context, read func(context.Context, Tx) error,
) error {
	return s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		return read(ctx, tables.NewTx(tx))
	})
}

// Follow makes following all that zk follows of repository.
func (s Store) Follow(
	ctx context.Context, repository string, following []Followed,
) error {
	writes := []Write{unfollow(repository)}
	for _, f := range following {
		writes = append(writes, tables.Does(tables.Queries().NewInsert().
			Model(&followedRow{Followed: f})))
	}
	return s.Keep(ctx, writes...)
}

// Unfollow ends following repository. What is stored on its issues stays.
func (s Store) Unfollow(ctx context.Context, repository string) error {
	return s.Keep(ctx, unfollow(repository))
}

// unfollow is the write that ends following a repository.
func unfollow(repository string) Write {
	return tables.Does(tables.Queries().NewDelete().
		Model((*followedRow)(nil)).Where("repository = ?", repository))
}
