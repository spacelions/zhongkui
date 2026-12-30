package github

import (
	"context"
	"errors"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/changes"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/client"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/storage"
	"github.com/spacelions/zhongkui/internal/httpapi"
	"github.com/spacelions/zhongkui/internal/store"
)

// Poller polls GitHub and keeps what it saw.
type Poller struct {
	client client.Client
	store  store.Store
}

// NewPoller returns a Poller for the API at baseURL, on the background
// service's token, that keeps what it saw in s: it never reads a token from
// the environment.
func NewPoller(baseURL string, s store.Store) Poller {
	return Poller{client: client.NewForService(baseURL), store: s}
}

// Poll asks GitHub about poll's repositories, compares what it returns with
// what was kept, and keeps the pull requests, the changes in them, the marks
// of what was seen and the summaries of the main branches. It returns failure,
// why GitHub gave no response, or err, a failure to read or keep what is kept.
func (p Poller) Poll(
	ctx context.Context, poll forge.Poll,
) (failure *forge.Failure, err error) {
	open, seen, err := storage.Known(ctx, p.store, poll.Repositories)
	if err != nil {
		return nil, err
	}
	watched := make(map[string]changes.Watch, len(poll.Watched))
	polled := make(map[string]bool, len(poll.Watched))
	for key, w := range poll.Watched {
		watched[key] = changes.Watch{Followed: w.Followed, From: w.From}
		polled[key] = true
	}
	result, why := p.client.Query(ctx, client.Poll{
		Repositories: poll.Repositories, Watched: polled,
		ChangedSince: poll.ChangedSince, Seen: seen, Open: open,
	})
	if why != nil {
		return failed(why), nil
	}
	kept, err := storage.These(ctx, p.store, result.PullRequests)
	if err != nil {
		return nil, err
	}
	changed := changes.Of(kept, result.PullRequests, watched)
	changes.KeepMergeable(kept, result.PullRequests)
	return nil, storage.Keep(ctx, p.store, result, changed, poll.Asked)
}

// failed tells why GitHub gave no response in zk's words.
func failed(why error) *forge.Failure {
	until, backOff := httpapi.Wait(why)
	return &forge.Failure{
		Reason: why.Error(), Until: until, BackOff: backOff,
		Redirected: errors.Is(why, httpapi.ErrRedirect),
	}
}
