package follow

import (
	"context"
	"errors"
	"fmt"

	"github.com/spacelions/zhongkui/internal/sharedkernel"
)

// ErrUnconfigured reports that Watchlist was used without a Store.
var ErrUnconfigured = errors.New("follow watchlist has no store")

// Store persists validated followed subscriptions for Watchlist.
type Store interface {
	Load(ctx context.Context) (List, error)
	Save(ctx context.Context, subscription Subscription) error
	Delete(ctx context.Context, repository sharedkernel.Repository) error
}

// Watchlist reads and updates what zk follows, failing closed when unconfigured
// or handed zero-value domain inputs. Use New; the zero value fails closed.
type Watchlist struct{ store Store }

// New returns a Watchlist backed by s.
func New(s Store) Watchlist {
	return Watchlist{store: s}
}

// Now returns all followed subscriptions in canonical order. An unconfigured
// Watchlist or load error fails closed with an empty List and error.
func (w Watchlist) Now(ctx context.Context) (List, error) {
	if w.store == nil {
		return List{}, ErrUnconfigured
	}
	return w.store.Load(ctx)
}

// Follow replaces a repository's projects with subscription. An unconfigured
// Watchlist or zero subscription fails closed before calling Save.
func (w Watchlist) Follow(
	ctx context.Context, subscription Subscription,
) error {
	if w.store == nil {
		return ErrUnconfigured
	}
	if subscription.IsZero() {
		return fmt.Errorf("%w: empty subscription", ErrSubscription)
	}
	return w.store.Save(ctx, subscription)
}

// Unfollow deletes repository's subscription. An unconfigured Watchlist or
// zero-value repository fails closed before calling Delete.
func (w Watchlist) Unfollow(
	ctx context.Context, repository sharedkernel.Repository,
) error {
	if w.store == nil {
		return ErrUnconfigured
	}
	if repository.String() == "" {
		_, err := ParseRepository("")
		return err
	}
	return w.store.Delete(ctx, repository)
}
