// Package sqlite persists follow subscriptions in zk's table following
// through internal/store. Only cmd/zk/main.go wires this store into
// follow.New.
package sqlite

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/sharedkernel"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
)

// Store implements follow.Store over table following via Load, Save, and
// Delete, reconstituting validated domain values on read.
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

type group struct {
	repo     sharedkernel.Repository
	projects []follow.Project
}

// Load reads table following in one transaction and reconstitutes a validated,
// canonically ordered follow.List. Corrupt rows fail closed.
func (s Store) Load(ctx context.Context) (follow.List, error) {
	var rows []row
	err := s.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		return tables.DB(tx).NewSelect().Model(&rows).Scan(ctx)
	})
	if err != nil {
		return follow.List{}, err
	}
	groups := map[string]*group{}
	for _, r := range rows {
		repo, err := follow.ParseRepository(r.Repository)
		if err != nil {
			return follow.List{}, err
		}
		project, err := follow.NewProject(r.Project, r.Name)
		if err != nil {
			return follow.List{}, err
		}
		key := repo.Key()
		if g, ok := groups[key]; ok {
			if g.repo.String() != repo.String() {
				return follow.List{}, fmt.Errorf(
					"followed repository %q conflicts with %q: %w",
					repo.String(), g.repo.String(), follow.ErrSubscription,
				)
			}
			g.projects = append(g.projects, project)
			continue
		}
		groups[key] = &group{repo: repo, projects: []follow.Project{project}}
	}
	subs := make([]follow.Subscription, 0, len(groups))
	for _, g := range groups {
		sub, err := follow.NewSubscription(g.repo, g.projects)
		if err != nil {
			return follow.List{}, err
		}
		subs = append(subs, sub)
	}
	return follow.NewList(subs)
}

// Save atomically replaces the repository's projects, matching
// case-insensitively and preserving subscription's repository letter case.
func (s Store) Save(
	ctx context.Context, subscription follow.Subscription,
) error {
	if subscription.IsZero() {
		return fmt.Errorf("%w: empty subscription", follow.ErrSubscription)
	}
	name := subscription.Repository().String()
	writes := []store.Write{deleteByRepository(name)}
	for _, p := range subscription.Projects() {
		writes = append(writes, tables.Does(tables.Queries().NewInsert().
			Model(&row{Repository: name, Project: p.ID(), Name: p.Name()})))
	}
	return s.store.Keep(ctx, writes...)
}

// Delete removes repository's rows, matching case-insensitively.
func (s Store) Delete(
	ctx context.Context, repository sharedkernel.Repository,
) error {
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
