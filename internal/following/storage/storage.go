// Package storage keeps what zk follows in zk's table following through
// internal/store and bun, implementing following.Reader and following.Writer.
package storage

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/following"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
)

var (
	_ following.Reader = Adapter{}
	_ following.Writer = Adapter{}
)

// Adapter persists what zk follows in s.
type Adapter struct {
	store store.Store
}

// New returns an Adapter backed by s.
func New(s store.Store) Adapter {
	return Adapter{store: s}
}

// row is a row of the table following.
type row struct {
	bun.BaseModel `bun:"table:following"`

	Repository string
	Project    string
	Name       string
}

// Now returns all that s keeps of what zk follows, in one read, in the order
// of the repositories, or nil when it follows nothing.
func (a Adapter) Now(ctx context.Context) (following.Following, error) {
	var result following.Following
	err := a.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var rows []row
		err := tables.DB(tx).NewSelect().Model(&rows).
			Order("repository", "name", "project").Scan(ctx)
		if err != nil {
			return err
		}
		for _, r := range rows {
			entry, err := following.NewFollowed(r.Repository, r.Project, r.Name)
			if err != nil {
				return err
			}
			result = append(result, entry)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// Follow keeps in s that zk follows repository with each project in projects,
// in place of what it followed the repository with: all of it, or nothing.
func (a Adapter) Follow(
	ctx context.Context, repository string, projects []following.Project,
) error {
	repo, err := following.ParseRepository(repository)
	if err != nil {
		return err
	}
	writes := []store.Write{unfollow(repo.String())}
	for _, p := range projects {
		writes = append(writes, tables.Does(tables.Queries().NewInsert().
			Model(&row{
				Repository: repo.String(), Project: p.ID, Name: p.Name,
			})))
	}
	return a.store.Keep(ctx, writes...)
}

// Unfollow keeps in s that zk no longer follows repository.
func (a Adapter) Unfollow(ctx context.Context, repository string) error {
	repo, err := following.ParseRepository(repository)
	if err != nil {
		return err
	}
	return a.store.Keep(ctx, unfollow(repo.String()))
}

// unfollow is the write that ends following repository.
func unfollow(repository string) store.Write {
	return tables.Does(tables.Queries().NewDelete().
		Model((*row)(nil)).Where("repository = ?", repository))
}
