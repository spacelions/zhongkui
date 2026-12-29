package github

import (
	"context"
	"errors"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/github/internal/changes"
	"github.com/spacelions/zhongkui/internal/github/internal/client"
	"github.com/spacelions/zhongkui/internal/github/internal/response"
	"github.com/spacelions/zhongkui/internal/github/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
)

// PollCommand polls GitHub and keeps what it saw. Only the background
// service's polling gets one.
type PollCommand struct {
	client client.Client
	store  store.Store
}

// NewPollCommand returns a PollCommand for the API at baseURL, on the
// background service's token, that keeps what it saw in s: it never reads
// GITHUB_TOKEN or GH_TOKEN.
func NewPollCommand(baseURL string, s store.Store) PollCommand {
	return PollCommand{client: client.NewForService(baseURL), store: s}
}

// Run asks GitHub about poll's repositories and compares what it returns
// with what was kept. It returns what to keep, with the marks of what was seen
// and the summaries of the main branches, or failure, why GitHub gave no
// response. err is a failure to read or encode what is kept.
func (c PollCommand) Run(
	ctx context.Context, poll Poll,
) (writes []store.Write, failure, err error) {
	var open []response.GitHubPullRequest
	var seen map[string]string
	err = c.store.Read(ctx, func(ctx context.Context, db bun.IDB) error {
		var openErr, seenErr error
		open, openErr = storage.Open(ctx, db, poll.Repositories)
		seen, seenErr = storage.Seen(ctx, db)
		return errors.Join(openErr, seenErr)
	})
	if err != nil {
		return nil, nil, err
	}
	watched := make(map[string]changes.Watch, len(poll.Watched))
	polled := make(map[string]bool, len(poll.Watched))
	for key, w := range poll.Watched {
		watched[key] = changes.Watch{Followed: w.Followed, From: w.From}
		polled[key] = true
	}
	result, failure := c.client.Query(ctx, client.Poll{
		Repositories: poll.Repositories, Watched: polled,
		ChangedSince: poll.ChangedSince, Seen: seen, Open: open,
	})
	if failure != nil {
		return nil, failure, nil
	}
	var kept []response.GitHubPullRequest
	err = c.store.Read(ctx, func(ctx context.Context, db bun.IDB) error {
		var rErr error
		kept, rErr = storage.These(ctx, db, result.PullRequests)
		return rErr
	})
	if err != nil {
		return nil, nil, err
	}
	changed := changes.Of(kept, result.PullRequests, watched)
	changes.KeepMergeable(kept, result.PullRequests)
	writes, err = storage.Keep(result.PullRequests, changed,
		poll.Asked, result.Seen, result.Main)
	return writes, nil, err
}
