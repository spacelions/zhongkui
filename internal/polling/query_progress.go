package polling

import (
	"context"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/polling/internal/schedule"
	"github.com/spacelions/zhongkui/internal/polling/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker"
)

// ProgressQuery reads how far the background service's polls have come.
// Only zk dashboard gets one.
type ProgressQuery struct{ store store.Store }

// NewProgressQuery returns a ProgressQuery that reads the records kept in s.
func NewProgressQuery(s store.Store) ProgressQuery {
	return ProgressQuery{store: s}
}

// Now returns whether the background service that started last has polled
// what zk follows now, and each service whose last poll got no response.
func (q ProgressQuery) Now(ctx context.Context) (Progress, error) {
	k, err := storage.Read(ctx, q.store)
	if err != nil {
		return Progress{}, err
	}
	progress := Progress{Polled: schedule.Polled(k)}
	for _, side := range []struct {
		service string
		forge   bool
		poll    storage.Poll
	}{{tracker.Service, false, k.Tracker}, {forge.Service, true, k.Forge}} {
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
