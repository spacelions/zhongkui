package polling

import (
	"context"
	"log/slog"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/polling/internal/schedule"
	"github.com/spacelions/zhongkui/internal/polling/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker"
)

// How often the background service polls each outside service.
const (
	TrackerInterval = schedule.TrackerInterval
	ForgeInterval   = schedule.ForgeInterval
)

// PollCommand polls one outside service, time after time, and keeps the
// record of each poll. Only the background service gets one of each.
type PollCommand struct {
	side     schedule.Side
	followed FollowingStore
	store    store.Store
}

// NewTracker returns a PollCommand that polls the tracker through command,
// which keeps what it brought, for what followed tells that zk follows, and
// keeps the record of each poll in s.
func NewTracker(
	command tracker.PollCommand, followed FollowingStore,
	s store.Store,
) PollCommand {
	side := schedule.TrackerSide(askTracker(command), tracker.Service)
	return PollCommand{side: side, followed: followed, store: s}
}

// NewForge returns a PollCommand that polls the forge through command, which
// keeps what it brought, for what followed tells that zk follows, and keeps
// the record of each poll in s.
func NewForge(
	command forge.PollCommand, followed FollowingStore,
	s store.Store,
) PollCommand {
	side := schedule.ForgeSide(askForge(command), forge.Service)
	return PollCommand{side: side, followed: followed, store: s}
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
			return read(ctx, c.followed, c.store)
		},
		Keep: func(ctx context.Context, p storage.Poll) error {
			return storage.Keep(ctx, c.store, row, p)
		},
	}
	return schedule.New(c.side, records, started, log, wake).Run(ctx)
}

// read reads what zk follows through followed, then what s keeps of the
// background service and of each poll, as today's order has it: what is
// followed is read before what it is compared with.
func read(
	ctx context.Context, followed FollowingStore, s store.Store,
) (storage.Kept, error) {
	now, err := followed.Load(ctx)
	if err != nil {
		return storage.Kept{}, err
	}
	k, err := storage.Read(ctx, s)
	for _, item := range now.All() {
		repo := item.Repository().String()
		for _, p := range item.Projects() {
			k.Following = append(k.Following, storage.Followed{
				Repository: repo, Project: p.ID(), Name: p.Name(),
			})
		}
	}
	k.Projects = now.ProjectIDs()
	repos := now.Repositories()
	k.Repositories = make([]string, 0, len(repos))
	for _, repo := range repos {
		k.Repositories = append(k.Repositories, repo.String())
	}
	return k, err
}

// askTracker asks the tracker through command about the projects of asking,
// and tells why it gave no response in the schedule's words.
func askTracker(command tracker.PollCommand) schedule.Ask {
	return func(
		ctx context.Context, a schedule.Asking,
	) (*schedule.Failure, error) {
		failed, err := command.Run(ctx, tracker.Poll{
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

// askForge asks the forge through command about the repositories of asking,
// each with since when zk has been writing its changes down, and tells why it
// gave no response in the schedule's words.
func askForge(command forge.PollCommand) schedule.Ask {
	return func(
		ctx context.Context, a schedule.Asking,
	) (*schedule.Failure, error) {
		watched := make(map[string]forge.Watch, len(a.From))
		for key, from := range a.From {
			watched[key] = forge.Watch{Followed: a.Followed[key], From: from}
		}
		failed, err := command.Run(ctx, forge.Poll{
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
