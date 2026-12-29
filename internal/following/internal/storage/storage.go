// Package storage keeps what zk follows, in zk's table following, in reads
// and writes of the store that it is handed; the store runs the table's
// upgrades. It is the one room behind the following door that uses the
// store.
package storage

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
)

// Followed is a repository that zk follows, with one project of the
// tracker, as a row of the table following keeps it.
type Followed struct {
	Repository string
	Project    string
	Name       string
}

// row is a row of the table following.
type row struct {
	bun.BaseModel `bun:"table:following"`
	Followed
}

// Read returns all that s keeps of what zk follows, in one read, in the
// order of the repositories, or nil when it follows nothing.
func Read(ctx context.Context, s store.Store) ([]Followed, error) {
	var followed []Followed
	err := s.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var rows []row
		err := tables.DB(tx).NewSelect().Model(&rows).
			Order("repository", "name", "project").Scan(ctx)
		for _, r := range rows {
			followed = append(followed, r.Followed)
		}
		return err
	})
	return followed, err
}

// Follow keeps in s that zk follows repository with each of following, in
// place of what it followed the repository with: all of it, or nothing.
func Follow(
	ctx context.Context, s store.Store, repository string, following []Followed,
) error {
	writes := []store.Write{unfollow(repository)}
	for _, f := range following {
		writes = append(writes, tables.Does(tables.Queries().NewInsert().
			Model(&row{Followed: f})))
	}
	return s.Keep(ctx, writes...)
}

// Unfollow keeps in s that zk no longer follows repository.
func Unfollow(ctx context.Context, s store.Store, repository string) error {
	return s.Keep(ctx, unfollow(repository))
}

// unfollow is the write that ends following repository.
func unfollow(repository string) store.Write {
	return tables.Does(tables.Queries().NewDelete().
		Model((*row)(nil)).Where("repository = ?", repository))
}
