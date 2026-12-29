package polling

import (
	"context"
	"log/slog"
	"time"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/polling/internal/schedule"
	"github.com/spacelions/zhongkui/internal/polling/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
)

// How often the background service polls each outside service.
const (
	LinearInterval = schedule.LinearInterval
	GitHubInterval = schedule.GitHubInterval
)

// PollCommand polls one outside service, time after time, and keeps the
// record of each poll. Only the background service gets one of each.
type PollCommand struct {
	side  schedule.Side
	store store.Store
}

// NewLinear returns a PollCommand that polls Linear through command, which
// keeps what it brought, and keeps the record of each poll in s.
func NewLinear(command linear.PollCommand, s store.Store) PollCommand {
	return PollCommand{side: schedule.LinearSide(askLinear(command)), store: s}
}

// NewGitHub returns a PollCommand that polls GitHub through command, which
// keeps what it brought, and keeps the record of each poll in s.
func NewGitHub(command github.PollCommand, s store.Store) PollCommand {
	return PollCommand{side: schedule.GitHubSide(askGitHub(command)), store: s}
}

// Run polls the service, time after time, for the background service that
// started then, until ctx is done or the database fails. It logs to log
// when the service gives no response and when it responds again, and
// signals wake, when it is not nil, after each poll is kept.
func (c PollCommand) Run(
	ctx context.Context, started time.Time, log *slog.Logger,
	wake chan<- struct{},
) error {
	row := c.side.Row()
	records := schedule.Records{
		Read: func(ctx context.Context) (storage.Kept, error) {
			return storage.Read(ctx, c.store)
		},
		Keep: func(ctx context.Context, p storage.Poll) error {
			return storage.Keep(ctx, c.store, row, p)
		},
	}
	return schedule.New(c.side, records, started, log, wake).Run(ctx)
}

// askLinear asks Linear through command about the projects of asking, and
// tells why it gave no response in the schedule's words.
func askLinear(command linear.PollCommand) schedule.Ask {
	return func(
		ctx context.Context, a schedule.Asking,
	) (*schedule.Failure, error) {
		failed, err := command.Run(ctx, linear.Poll{
			Projects: a.Names, From: a.From,
			ChangedSince: a.ChangedSince, Asked: a.Asked,
		})
		if err != nil || failed == nil {
			return nil, err
		}
		return &schedule.Failure{
			Reason: failed.Reason, Until: failed.Until,
			BackOff: failed.BackOff, Redirected: failed.Redirected,
		}, nil
	}
}

// askGitHub asks GitHub through command about the repositories of asking,
// each with since when zk has been writing its changes down, and tells why
// it gave no response in the schedule's words.
func askGitHub(command github.PollCommand) schedule.Ask {
	return func(
		ctx context.Context, a schedule.Asking,
	) (*schedule.Failure, error) {
		watched := make(map[string]github.Watch, len(a.From))
		for key, from := range a.From {
			watched[key] = github.Watch{Followed: a.Followed[key], From: from}
		}
		failed, err := command.Run(ctx, github.Poll{
			Repositories: a.Names, Watched: watched,
			ChangedSince: a.ChangedSince, Asked: a.Asked,
		})
		if err != nil || failed == nil {
			return nil, err
		}
		return &schedule.Failure{
			Reason: failed.Reason, Until: failed.Until,
			BackOff: failed.BackOff, Redirected: failed.Redirected,
		}, nil
	}
}
