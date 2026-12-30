package polling

import (
	"context"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/polling/internal/schedule"
	"github.com/spacelions/zhongkui/internal/polling/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
)

// ProgressQuery reads how far the background service's polls have come.
// Only zk dashboard gets one.
type ProgressQuery struct {
	trackerService string
	followed       Followed
	store          store.Store
}

// NewProgressQuery returns a ProgressQuery that reports the tracker as
// trackerService and reads the records kept in s, for what followed tells that
// zk follows.
func NewProgressQuery(
	trackerService string, followed Followed, s store.Store,
) ProgressQuery {
	return ProgressQuery{
		trackerService: trackerService, followed: followed, store: s,
	}
}

// Now returns whether the background service that started last has polled
// what zk follows now, and each service whose last poll got no response.
func (q ProgressQuery) Now(ctx context.Context) (Progress, error) {
	k, err := read(ctx, q.followed, q.store)
	if err != nil {
		return Progress{}, err
	}
	progress := Progress{Polled: schedule.Polled(k)}
	for _, side := range []struct {
		service string
		forge   bool
		poll    storage.Poll
	}{{q.trackerService, false, k.Tracker}, {forge.Service, true, k.Forge}} {
		if side.poll.Failure != "" {
			progress.Outages = append(progress.Outages, Outage{
				Service: side.service, Forge: side.forge,
				Reason:    side.poll.Failure,
				Responded: side.poll.Responded, Redirected: side.poll.Redirected,
			})
		}
	}
	return progress, nil
}
