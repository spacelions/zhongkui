package linear

import (
	"context"

	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/client"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/response"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/storage"
)

// Poll polls Linear and keeps what it saw. Only the background service's
// polling gets one.
type Poll struct {
	client client.Client
	key    Key
	store  store.Store
}

// NewPoll returns a Poll for the API at baseURL, which cmd/zk reads from the
// environment, that gets its key with key at each poll and keeps what it saw
// in s.
func NewPoll(baseURL string, key Key, s store.Store) Poll {
	return Poll{client: client.New(baseURL), key: key, store: s}
}

// Run asks Linear about poll's projects, compares what it returns with what
// was kept, and keeps the issues and the changes in them. It returns failure,
// why Linear gave no response, which is also that there is no key, or err, a
// failure to read or keep what is kept.
func (p Poll) Run(
	ctx context.Context, poll tracker.Poll,
) (failure *tracker.Failure, err error) {
	open, err := storage.Open(ctx, p.store, poll.Projects)
	if err != nil {
		return nil, err
	}
	key, why := p.key(ctx)
	if why != nil {
		return failed(why), nil
	}
	result, why := p.client.Query(ctx, key, client.Poll{
		Projects: poll.Projects, ChangedSince: poll.ChangedSince, Open: open,
	})
	if why != nil {
		return failed(why), nil
	}
	cameIDs := make([]string, 0, len(result.Issues))
	for _, i := range result.Issues {
		cameIDs = append(cameIDs, i.ID)
	}
	keptRaw, err := storage.These(ctx, p.store, cameIDs)
	if err != nil {
		return nil, err
	}
	kept, err := translateIssues(keptRaw)
	if err != nil {
		return nil, err
	}
	came, err := translateIssues(result.Issues)
	if err != nil {
		return failed(err), nil
	}
	var history map[string][]response.LinearHistoryEntry
	needed := tracker.HistoryNeeded(kept, came, poll.From)
	if len(needed) > 0 {
		history, why = p.client.Histories(ctx, key, needed)
		if why != nil {
			return failed(why), nil
		}
	}
	changed := tracker.Changes(kept, came, translateHistory(history), poll.From)
	return nil, storage.Keep(ctx, p.store, result.Issues, changed, poll.Asked)
}
