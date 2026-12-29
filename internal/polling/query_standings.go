package polling

import (
	"context"

	"github.com/spacelions/zhongkui/internal/following"
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/polling/internal/schedule"
	"github.com/spacelions/zhongkui/internal/polling/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker"
)

// StandingsQuery reads how what zk knows from each outside service stands.
// Only the review runner gets one, through the background service.
type StandingsQuery struct {
	followed following.FollowedQuery
	store    store.Store
}

// NewStandingsQuery returns a StandingsQuery that reads the records kept in
// s, for what followed tells that zk follows.
func NewStandingsQuery(
	followed following.FollowedQuery, s store.Store,
) StandingsQuery {
	return StandingsQuery{followed: followed, store: s}
}

// Now returns the standing of the tracker and of the forge.
func (q StandingsQuery) Now(ctx context.Context) (Standings, error) {
	k, err := read(ctx, q.followed, q.store)
	if err != nil {
		return Standings{}, err
	}
	standing := func(service string, p storage.Poll) Standing {
		return Standing{
			Service: service, Current: schedule.Current(k, p),
			Failure: p.Failure, Until: p.Until,
		}
	}
	return Standings{
		Tracker: standing(tracker.Service, k.Tracker),
		Forge:   standing(forge.Service, k.Forge),
	}, nil
}
