package linear

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/linear/internal/client"
	"github.com/spacelions/zhongkui/internal/linear/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
)

// PollCommand polls Linear and keeps what it saw. Only the background
// service's polling gets one.
type PollCommand struct {
	client client.Client
	key    Key
}

// NewPollCommand returns a PollCommand for the API at baseURL, the value of
// LINEAR_API_URL, that gets its key with key at each poll.
func NewPollCommand(baseURL string, key Key) PollCommand {
	return PollCommand{client: client.New(baseURL), key: key}
}

// Run asks Linear about poll's projects and compares the answer with what s
// keeps. It returns what to keep, the issues and the changes in them, or
// failure, why Linear gave no answer, which is also that there is no key.
// err is a failure to read or encode what is kept.
func (c PollCommand) Run(
	ctx context.Context, s store.Store, poll Poll,
) (writes []store.Write, failure, err error) {
	var open []client.Issue
	err = s.Read(ctx, func(ctx context.Context, db bun.IDB) error {
		var rErr error
		open, rErr = storage.Open(ctx, db, poll.Projects)
		return rErr
	})
	if err != nil {
		return nil, nil, err
	}
	key, failure := c.key(ctx)
	if failure != nil {
		return nil, failure, nil
	}
	var broken error
	answer, failure := c.client.Query(ctx, key, client.Poll{
		Projects: poll.Projects, From: poll.From,
		ChangedSince: poll.ChangedSince, Open: open,
		Stored: func(ids []string) ([]client.Issue, error) {
			var stored []client.Issue
			broken = s.Read(ctx, func(ctx context.Context, db bun.IDB) error {
				var rErr error
				stored, rErr = storage.These(ctx, db, ids)
				return rErr
			})
			return stored, broken
		},
	})
	if broken != nil {
		return nil, nil, broken
	}
	if failure != nil {
		return nil, failure, nil
	}
	writes, err = storage.Keep(answer.Issues, answer.Changes, poll.Asked)
	return writes, nil, err
}
