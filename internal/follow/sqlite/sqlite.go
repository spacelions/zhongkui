// Package sqlite persists what zk follows in zk's table following through
// internal/store. Only cmd/zk/main.go wires this adapter.
package sqlite

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/sharedkernel"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
)

// Adapter reads and replaces followed repositories in table following.
type Adapter struct{ store store.Store }

// New returns an Adapter backed by s.
func New(s store.Store) Adapter {
	return Adapter{store: s}
}

// row maps table following privately behind the adapter.
type row struct {
	bun.BaseModel `bun:"table:following"`

	Repository string
	Project    string
	Name       string
}

// Now returns all followed entries in one read, ordered by repository, name,
// and project. Any scan or validation error fails closed with nil, err.
func (a Adapter) Now(ctx context.Context) (follow.List, error) {
	var list follow.List
	err := a.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var rows []row
		if err := tables.DB(tx).NewSelect().Model(&rows).
			Order("repository", "name", "project").Scan(ctx); err != nil {
			return err
		}
		for _, r := range rows {
			entry, err := follow.NewEntry(r.Repository, r.Project, r.Name)
			if err != nil {
				return err
			}
			list = append(list, entry)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return list, nil
}

// Follow atomically replaces repository's projects, matching case-insensitively
// and preserving repository's letter case. A zero-value repository fails closed
// before writing.
func (a Adapter) Follow(
	ctx context.Context, repository sharedkernel.Repository,
	projects []follow.Project,
) error {
	if repository.String() == "" {
		_, err := follow.ParseRepository("")
		return err
	}
	name := repository.String()
	writes := []store.Write{unfollow(name)}
	for _, p := range projects {
		writes = append(writes, tables.Does(tables.Queries().NewInsert().
			Model(&row{Repository: name, Project: p.ID, Name: p.Name})))
	}
	return a.store.Keep(ctx, writes...)
}

// Unfollow deletes repository's rows, matching case-insensitively. A
// zero-value repository fails closed before writing.
func (a Adapter) Unfollow(
	ctx context.Context, repository sharedkernel.Repository,
) error {
	if repository.String() == "" {
		_, err := follow.ParseRepository("")
		return err
	}
	return a.store.Keep(ctx, unfollow(repository.String()))
}

func unfollow(repository string) store.Write {
	return tables.Does(tables.Queries().NewDelete().
		Model((*row)(nil)).Where("repository = ?", repository))
}
