// Package sqlite persists follow records in zk's table following through
// internal/store. Only cmd/zk/main.go wires this adapter into follow.New.
package sqlite

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/sharedkernel"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
)

// Adapter implements follow.Store over table following via Load, Replace, and
// Delete without performing domain validation.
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

// Load returns all rows from table following in one read, ordered by
// repository, name, and project, without validating repository names.
func (a Adapter) Load(ctx context.Context) ([]follow.Record, error) {
	var records []follow.Record
	err := a.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var rows []row
		if err := tables.DB(tx).NewSelect().Model(&rows).
			Order("repository", "name", "project").Scan(ctx); err != nil {
			return err
		}
		for _, r := range rows {
			records = append(records, follow.Record{
				Repository: r.Repository,
				Project:    r.Project,
				Name:       r.Name,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return records, nil
}

// Replace atomically replaces repository's projects, matching
// case-insensitively and preserving repository's letter case.
func (a Adapter) Replace(
	ctx context.Context, repository sharedkernel.Repository,
	projects []follow.Project,
) error {
	name := repository.String()
	writes := []store.Write{deleteByRepository(name)}
	for _, p := range projects {
		writes = append(writes, tables.Does(tables.Queries().NewInsert().
			Model(&row{Repository: name, Project: p.ID, Name: p.Name})))
	}
	return a.store.Keep(ctx, writes...)
}

// Delete removes repository's rows, matching case-insensitively.
func (a Adapter) Delete(
	ctx context.Context, repository sharedkernel.Repository,
) error {
	return a.store.Keep(ctx, deleteByRepository(repository.String()))
}

func deleteByRepository(repository string) store.Write {
	return tables.Does(tables.Queries().NewDelete().
		Model((*row)(nil)).Where("repository = ?", repository))
}
