package polling

import (
	"context"

	"github.com/spacelions/zhongkui/internal/polling/internal/schedule"
	"github.com/spacelions/zhongkui/internal/polling/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
)

// StandingsQuery reads how what zk knows from each outside service stands.
// Only the review runner gets one, through the background service.
type StandingsQuery struct{ store store.Store }

// NewStandingsQuery returns a StandingsQuery that reads the records kept in
// s.
func NewStandingsQuery(s store.Store) StandingsQuery {
	return StandingsQuery{store: s}
}

// Now returns the standing of Linear and of GitHub.
func (q StandingsQuery) Now(ctx context.Context) (Standings, error) {
	k, err := storage.Read(ctx, q.store)
	if err != nil {
		return Standings{}, err
	}
	standing := func(p storage.Poll) Standing {
		return Standing{
			Current: schedule.Current(k, p), Failure: p.Failure, Until: p.Until,
		}
	}
	return Standings{Linear: standing(k.Linear), GitHub: standing(k.GitHub)}, nil
}
