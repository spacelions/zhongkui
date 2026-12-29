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
	store  store.Store
}

// NewPollCommand returns a PollCommand for the API at baseURL, the value of
// LINEAR_API_URL, that gets its key with key at each poll and keeps what it
// saw in s.
func NewPollCommand(baseURL string, key Key, s store.Store) PollCommand {
	return PollCommand{client: client.New(baseURL), key: key, store: s}
}

// Run asks Linear about poll's projects and compares the answer with what
// was kept. It returns what to keep, the issues and the changes in them, or
// failure, why Linear gave no answer, which is also that there is no key.
// err is a failure to read or encode what is kept.
func (c PollCommand) Run(
	ctx context.Context, poll Poll,
) (writes []store.Write, failure, err error) {
	var open []client.Issue
	err = c.store.Read(ctx, func(ctx context.Context, db bun.IDB) error {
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
	result, failure := c.client.Query(ctx, key, client.Poll{
		Projects: poll.Projects, From: poll.From,
		ChangedSince: poll.ChangedSince, Open: open,
		Stored: func(ids []string) ([]client.Issue, error) {
			var stored []client.Issue
			broken = c.store.Read(ctx, func(ctx context.Context, db bun.IDB) error {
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
	writes, err = storage.Keep(result.Issues, result.Changes, poll.Asked)
	return writes, nil, err
}
