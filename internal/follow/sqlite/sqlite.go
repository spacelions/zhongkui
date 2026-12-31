// Package sqlite implements package follow's persistence guarantees in zk's
// table following through internal/store. Only cmd/zk/main.go wires this
// store into callers.
package sqlite

import (
	"context"
	"errors"
	"fmt"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/sharedkernel"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
)

// ErrUnconfigured reports that Store was used without a configured store.Store.
var ErrUnconfigured = errors.New("follow sqlite store is not configured")

// Store persists followed repositories in table following via Load, Save, and
// Delete, enforcing package follow's persistence guarantees and reconstituting
// validated domain values on read. Use New; the zero value fails closed.
type Store struct{ store store.Store }

// New returns a Store backed by s.
func New(s store.Store) Store {
	return Store{store: s}
}

// row maps table following privately behind the store.
type row struct {
	bun.BaseModel `bun:"table:following"`

	Repository string
	Project    string
	Name       string
}

// Load reads table following in one transaction and reconstitutes a validated,
// canonically ordered follow.List. Corrupt rows fail closed.
func (s Store) Load(ctx context.Context) (follow.List, error) {
	if s.store == (store.Store{}) {
		return follow.List{}, ErrUnconfigured
	}
	var rows []row
	err := s.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		return tables.DB(tx).NewSelect().Model(&rows).Scan(ctx)
	})
	if err != nil {
		return follow.List{}, err
	}
	groups := map[sharedkernel.Repository][]follow.Project{}
	var order []sharedkernel.Repository
	for _, r := range rows {
		repo, err := follow.ParseRepository(r.Repository)
		if err != nil {
			return follow.List{}, err
		}
		project, err := follow.NewProject(r.Project, r.Name)
		if err != nil {
			return follow.List{},
				fmt.Errorf("followed repository %q: %w", repo.String(), err)
		}
		if _, ok := groups[repo]; !ok {
			order = append(order, repo)
		}
		groups[repo] = append(groups[repo], project)
	}
	items := make([]follow.Followed, 0, len(order))
	for _, repo := range order {
		item, err := follow.NewFollowed(repo, groups[repo])
		if err != nil {
			return follow.List{}, err
		}
		items = append(items, item)
	}
	return follow.NewList(items)
}

// Save atomically replaces the repository's projects, matching
// case-insensitively and preserving item's repository letter case.
func (s Store) Save(ctx context.Context, item follow.Followed) error {
	if s.store == (store.Store{}) {
		return ErrUnconfigured
	}
	if item.IsZero() {
		return fmt.Errorf("%w: empty entry", follow.ErrFollowed)
	}
	name := item.Repository().String()
	writes := []store.Write{deleteByRepository(name)}
	for _, p := range item.Projects() {
		writes = append(writes, tables.Does(tables.Queries().NewInsert().
			Model(&row{Repository: name, Project: p.ID(), Name: p.Name()})))
	}
	return s.store.Keep(ctx, writes...)
}

// Delete removes repository's rows, matching case-insensitively.
func (s Store) Delete(
	ctx context.Context, repository sharedkernel.Repository,
) error {
	if s.store == (store.Store{}) {
		return ErrUnconfigured
	}
	if repository.String() == "" {
		_, err := follow.ParseRepository("")
		return err
	}
	return s.store.Keep(ctx, deleteByRepository(repository.String()))
}

func deleteByRepository(repository string) store.Write {
	return tables.Does(tables.Queries().NewDelete().
		Model((*row)(nil)).Where("repository = ? COLLATE NOCASE", repository))
}
