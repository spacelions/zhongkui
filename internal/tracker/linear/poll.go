package linear

import (
	"context"
	"errors"

	"github.com/spacelions/zhongkui/internal/httpapi"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/changes"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/client"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/response"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/storage"
)

// PollCommand polls the service and keeps what it saw. Only the background
// service's polling gets one.
type PollCommand struct {
	client client.Client
	key    Key
	store  store.Store
}

// NewPollCommand returns a PollCommand for the API at baseURL, which cmd/zk
// reads from the environment, that gets its key with key at each poll and
// keeps what it saw in s.
func NewPollCommand(baseURL string, key Key, s store.Store) PollCommand {
	return PollCommand{client: client.New(baseURL), key: key, store: s}
}

// Run asks the service about poll's projects, compares what it returns with
// what was kept, and keeps the issues and the changes in them. It returns
// failure, why the service gave no response, which is also that there is no
// key, or err, a failure to read or keep what is kept.
func (c PollCommand) Run(
	ctx context.Context, poll tracker.Poll,
) (failure *tracker.Failure, err error) {
	open, err := storage.Open(ctx, c.store, poll.Projects)
	if err != nil {
		return nil, err
	}
	key, why := c.key(ctx)
	if why != nil {
		return failed(why), nil
	}
	result, why := c.client.Query(ctx, key, client.Poll{
		Projects: poll.Projects, ChangedSince: poll.ChangedSince, Open: open,
	})
	if why != nil {
		return failed(why), nil
	}
	came := make([]string, 0, len(result.Issues))
	for _, i := range result.Issues {
		came = append(came, i.ID)
	}
	kept, err := storage.These(ctx, c.store, came)
	if err != nil {
		return nil, err
	}
	var history map[string][]response.LinearHistoryEntry
	needed := changes.HistoryNeeded(kept, result.Issues, poll.From)
	if len(needed) > 0 {
		history, why = c.client.Histories(ctx, key, needed)
		if why != nil {
			return failed(why), nil
		}
	}
	changed := changes.Of(kept, result.Issues, history, poll.From)
	return nil, storage.Keep(ctx, c.store, result.Issues, changed, poll.Asked)
}

// failed tells why the service gave no response in zk's words.
func failed(why error) *tracker.Failure {
	until, backOff := httpapi.Wait(why)
	return &tracker.Failure{
		Reason: why.Error(), Until: until, BackOff: backOff,
		Redirected: errors.Is(why, httpapi.ErrRedirect),
	}
}
