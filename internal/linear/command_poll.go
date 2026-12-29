package linear

import (
	"context"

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

// Run asks Linear about poll's projects, compares the answer with what was
// kept, and keeps the issues and the changes in them. It returns failure, why
// Linear gave no answer, which is also that there is no key, or err, a
// failure to read or keep what is kept.
func (c PollCommand) Run(ctx context.Context, poll Poll) (failure, err error) {
	open, err := storage.Open(ctx, c.store, poll.Projects)
	if err != nil {
		return nil, err
	}
	key, failure := c.key(ctx)
	if failure != nil {
		return failure, nil
	}
	var broken error
	result, failure := c.client.Query(ctx, key, client.Poll{
		Projects: poll.Projects, From: poll.From,
		ChangedSince: poll.ChangedSince, Open: open,
		Stored: func(ids []string) ([]client.Issue, error) {
			var stored []client.Issue
			stored, broken = storage.These(ctx, c.store, ids)
			return stored, broken
		},
	})
	if broken != nil {
		return nil, broken
	}
	if failure != nil {
		return failure, nil
	}
	return nil, storage.Keep(ctx, c.store, result.Issues, result.Changes,
		poll.Asked)
}
