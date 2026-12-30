package follow

import (
	"context"

	"github.com/spacelions/zhongkui/internal/sharedkernel"
)

// Record is one unvalidated row read from storage before Watchlist.Now
// validates its repository name.
type Record struct {
	Repository string
	Project    string
	Name       string
}

// Store persists followed repository records for Watchlist.
type Store interface {
	Load(ctx context.Context) ([]Record, error)
	Replace(
		ctx context.Context, repository sharedkernel.Repository,
		projects []Project,
	) error
	Delete(ctx context.Context, repository sharedkernel.Repository) error
}

// Watchlist reads and updates what zk follows, enforcing repository validation
// outside the persistence adapter. Use New; the zero value can do nothing.
type Watchlist struct{ store Store }

// New returns a Watchlist backed by s.
func New(s Store) Watchlist {
	return Watchlist{store: s}
}

// Now returns all followed entries in the order Load provides. Any load or
// repository validation error fails closed with nil, err.
func (w Watchlist) Now(ctx context.Context) (List, error) {
	records, err := w.store.Load(ctx)
	if err != nil {
		return nil, err
	}
	var list List
	for _, r := range records {
		entry, err := NewEntry(r.Repository, r.Project, r.Name)
		if err != nil {
			return nil, err
		}
		list = append(list, entry)
	}
	return list, nil
}

// Follow replaces repository's projects. A zero-value repository fails closed
// before calling Replace.
func (w Watchlist) Follow(
	ctx context.Context, repository sharedkernel.Repository,
	projects []Project,
) error {
	if repository.String() == "" {
		_, err := parseRepository("")
		return err
	}
	return w.store.Replace(ctx, repository, projects)
}

// Unfollow deletes repository's rows. A zero-value repository fails closed
// before calling Delete.
func (w Watchlist) Unfollow(
	ctx context.Context, repository sharedkernel.Repository,
) error {
	if repository.String() == "" {
		_, err := parseRepository("")
		return err
	}
	return w.store.Delete(ctx, repository)
}
