package github

import (
	"context"
	"errors"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/client"
	"github.com/spacelions/zhongkui/internal/httpapi"
)

// PullRequestStore reads and persists vendor-neutral pull requests, changes,
// and poll metadata for Poll.
type PullRequestStore interface {
	Known(
		ctx context.Context, repositories []string,
	) ([]forge.PullRequest, map[string]string, error)
	These(
		ctx context.Context, pullRequests []forge.PullRequest,
	) ([]forge.PullRequest, error)
	KeepPoll(
		ctx context.Context, snapshot forge.PollSnapshot,
		changed []forge.Change, asked time.Time,
	) error
}

// Poll polls GitHub and persists what it saw through a PullRequestStore. Use
// NewPoll; the zero value returns an error without panicking.
type Poll struct {
	client client.Client
	store  PullRequestStore
}

// NewPoll returns a Poll for the GitHub API at baseURL, on the background
// service's token, storing what it saw in s: it never reads a token from the
// environment.
func NewPoll(baseURL string, s PullRequestStore) Poll {
	return Poll{client: client.NewForService(baseURL), store: s}
}

// Run asks GitHub about poll's repositories, compares what it returns with
// what was kept, and saves pull requests, changes, marks, and main-branch
// summaries.
func (p Poll) Run(
	ctx context.Context, poll forge.Poll,
) (failure *forge.Failure, err error) {
	if p.store == nil {
		return nil, errors.New("pull request store is not configured")
	}
	open, seen, err := p.store.Known(ctx, poll.Repositories)
	if err != nil {
		return nil, err
	}
	polled := make(map[string]bool, len(poll.Watched))
	for key := range poll.Watched {
		polled[key] = true
	}
	snapshot, why := p.client.Query(ctx, client.Poll{
		Repositories: poll.Repositories, Watched: polled,
		ChangedSince: poll.ChangedSince, Seen: seen, Open: open,
	})
	if why != nil {
		return failed(why), nil
	}
	kept, err := p.store.These(ctx, snapshot.PullRequests)
	if err != nil {
		return nil, err
	}
	changed := forge.Changes(kept, snapshot.PullRequests, poll.Watched)
	forge.KeepMergeable(kept, snapshot.PullRequests)
	return nil, p.store.KeepPoll(ctx, snapshot, changed, poll.Asked)
}

func failed(why error) *forge.Failure {
	until, backOff := httpapi.Wait(why)
	return &forge.Failure{
		Reason: why.Error(), Until: until, BackOff: backOff,
		Redirected: errors.Is(why, httpapi.ErrRedirect),
	}
}
