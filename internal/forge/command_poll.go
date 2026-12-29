package forge

import (
	"context"
	"errors"

	"github.com/spacelions/zhongkui/internal/forge/internal/changes"
	"github.com/spacelions/zhongkui/internal/forge/internal/client"
	"github.com/spacelions/zhongkui/internal/forge/internal/storage"
	"github.com/spacelions/zhongkui/internal/httpapi"
	"github.com/spacelions/zhongkui/internal/store"
)

// PollCommand polls the service and keeps what it saw. Only the background
// service's polling gets one.
type PollCommand struct {
	client client.Client
	store  store.Store
}

// NewPollCommand returns a PollCommand for the API at baseURL, on the
// background service's token, that keeps what it saw in s: it never reads a
// token from the environment.
func NewPollCommand(baseURL string, s store.Store) PollCommand {
	return PollCommand{client: client.NewForService(baseURL), store: s}
}

// Run asks the service about poll's repositories, compares what it returns
// with what was kept, and keeps the pull requests, the changes in them, the
// marks of what was seen and the summaries of the main branches. It returns
// failure, why the service gave no response, or err, a failure to read or
// keep what is kept.
func (c PollCommand) Run(
	ctx context.Context, poll Poll,
) (failure *Failure, err error) {
	open, seen, err := storage.Known(ctx, c.store, poll.Repositories)
	if err != nil {
		return nil, err
	}
	watched := make(map[string]changes.Watch, len(poll.Watched))
	polled := make(map[string]bool, len(poll.Watched))
	for key, w := range poll.Watched {
		watched[key] = changes.Watch{Followed: w.Followed, From: w.From}
		polled[key] = true
	}
	result, why := c.client.Query(ctx, client.Poll{
		Repositories: poll.Repositories, Watched: polled,
		ChangedSince: poll.ChangedSince, Seen: seen, Open: open,
	})
	if why != nil {
		return failed(why), nil
	}
	kept, err := storage.These(ctx, c.store, result.PullRequests)
	if err != nil {
		return nil, err
	}
	changed := changes.Of(kept, result.PullRequests, watched)
	changes.KeepMergeable(kept, result.PullRequests)
	return nil, storage.Keep(ctx, c.store, result, changed, poll.Asked)
}

// failed tells why the service gave no response in zk's words.
func failed(why error) *Failure {
	until, backOff := httpapi.Wait(why)
	return &Failure{
		Reason: why.Error(), Until: until, BackOff: backOff,
		Redirected: errors.Is(why, httpapi.ErrRedirect),
	}
}
