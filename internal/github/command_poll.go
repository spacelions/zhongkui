package github

import (
	"context"
	"errors"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/github/internal/client"
	"github.com/spacelions/zhongkui/internal/github/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
)

// PollCommand polls GitHub and keeps what it saw. Only the background
// service's polling gets one.
type PollCommand struct {
	client client.Client
}

// NewPollCommand returns a PollCommand for the API at baseURL, on the
// background service's token: it never reads GITHUB_TOKEN or GH_TOKEN.
func NewPollCommand(baseURL string) PollCommand {
	return PollCommand{client: client.NewForService(baseURL)}
}

// Run asks GitHub about poll's repositories and compares the answer with
// what s keeps. It returns what to keep, with the marks of what was seen and
// main metadata, or failure, why GitHub gave no answer. err is a failure to
// read or encode what is kept.
func (l PollCommand) Run(
	ctx context.Context, s store.Store, poll Poll,
) (answers []store.Answer, failure, err error) {
	var open []client.PullRequest
	var seen map[string]string
	err = s.Read(ctx, func(ctx context.Context, db bun.IDB) error {
		var openErr, seenErr error
		open, openErr = storage.Open(ctx, db, poll.Repositories)
		seen, seenErr = storage.Seen(ctx, db)
		return errors.Join(openErr, seenErr)
	})
	if err != nil {
		return nil, nil, err
	}
	watched := make(map[string]client.Watch, len(poll.Watched))
	for key, w := range poll.Watched {
		watched[key] = client.Watch{Followed: w.Followed, From: w.From}
	}
	var broken error
	answer, failure := l.client.Query(ctx, client.Look{
		Repositories: poll.Repositories, Watched: watched,
		ChangedSince: poll.ChangedSince, Seen: seen, Open: open,
		Stored: func(
			these []client.PullRequest,
		) ([]client.PullRequest, error) {
			var stored []client.PullRequest
			broken = s.Read(ctx, func(ctx context.Context, db bun.IDB) error {
				var rErr error
				stored, rErr = storage.These(ctx, db, these)
				return rErr
			})
			return stored, broken
		},
	})
	if broken != nil || failure != nil {
		return nil, failure, broken
	}
	answers, err = storage.Keep(answer.PullRequests, answer.Changes,
		poll.Asked, answer.Seen, answer.Main)
	return answers, nil, err
}
