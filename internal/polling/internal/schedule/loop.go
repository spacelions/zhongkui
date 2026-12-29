// Package schedule decides when to poll an outside service, how long to wait
// after a poll that got no response, and from when the changes of each
// followed thing count. A loop polls one service, time after time, through
// the Ask its front door's side was made with, and reads and keeps its
// record only through the Records it is handed: it never sees the store.
package schedule

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/spacelions/zhongkui/internal/polling/internal/storage"
)

// pause is how long a loop rests before it checks what there is to do.
const pause = time.Second

// Records is how a loop reads what is kept and keeps the record of its own
// service.
type Records struct {
	Read func(ctx context.Context) (storage.Kept, error)
	Keep func(ctx context.Context, p storage.Poll) error
}

// Loop polls one outside service, time after time.
type Loop struct {
	Side
	records Records
	log     *slog.Logger
	// started is when this service did.
	started time.Time
	// wait is how long to leave between polls, when that is longer than usual.
	wait time.Duration
	// wake signals downstream workers after a poll is kept.
	wake chan<- struct{}
}

// New returns a loop that polls side for the background service that
// started then, with records, logging to log and waking wake, when it is
// not nil, after each poll is kept.
func New(
	side Side, records Records, started time.Time, log *slog.Logger,
	wake chan<- struct{},
) *Loop {
	return &Loop{
		Side: side, records: records, log: log, started: started, wake: wake,
	}
}

// Run takes turns until ctx is done or the database fails.
func (l *Loop) Run(ctx context.Context) error {
	for {
		// What fails as the service stops is not a failure.
		if err := l.turn(ctx); err != nil && ctx.Err() == nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pause):
		}
	}
}

// notify wakes downstream workers without blocking if a signal is pending.
func (l *Loop) notify() {
	if l.wake == nil {
		return
	}
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// turn checks what is to be done, and does it.
func (l *Loop) turn(ctx context.Context) error {
	kept, err := l.records.Read(ctx)
	if err != nil {
		return err
	}
	last := l.last(kept)
	keys := l.keys(kept)
	now := time.Now().Round(0)
	changed := !last.Service.Equal(l.started) ||
		!slices.Equal(last.Following, kept.Following)
	// A last poll in the future means that the clock was set back.
	due := last.Asked.After(now) ||
		now.Sub(last.Asked) >= max(l.wait, l.interval)
	poll := storage.Poll{
		Service: l.started, Following: kept.Following,
		Responded: last.Responded, Until: last.Until,
		// One that is followed again is polled for the first time.
		FollowedSince: stillFollowed(last.FollowedSince, keys),
	}
	switch {
	case len(kept.Following) == 0:
		if !changed && !due {
			return nil
		}
		poll.Asked = now
		// While a wait lasts, why stays for what is followed next.
		if now.Before(last.Until) {
			poll.Failure, poll.Redirected = last.Failure, last.Redirected
		}
	case now.Before(last.Until):
		if !changed {
			return nil
		}
		poll.Failure, poll.Redirected = last.Failure, last.Redirected
	case changed || due:
		poll.Asked, poll.Until = now, time.Time{}
		return l.poll(ctx, last, poll, kept)
	default:
		return nil
	}
	return l.keep(ctx, last, poll)
}

// keep keeps poll, made after last, the record read at the start of the
// turn, with the later wait of the two, and wakes the workers.
func (l *Loop) keep(ctx context.Context, last, poll storage.Poll) error {
	poll.Until = laterWait(last, poll)
	if err := l.records.Keep(ctx, poll); err != nil {
		return err
	}
	l.notify()
	return nil
}

// poll asks the outside service about what kept says is followed, whose
// front door keeps what it brought, and then keeps the poll. poll is what is
// written when it writes, but for what the response holds. When the poll
// cannot be kept, nothing is lost: the next poll asks again from the older
// time, and compares with what the door kept.
func (l *Loop) poll(
	ctx context.Context, last, poll storage.Poll, kept storage.Kept,
) error {
	failed, err := l.ask(ctx, asking(poll, last, l.names(kept)))
	// A poll that was cut off writes and logs nothing more.
	if err != nil || ctx.Err() != nil {
		return err
	}
	if failed == nil {
		poll.Responded = poll.Asked
		l.wait = 0
		poll.FollowedSince = followedFrom(
			poll.FollowedSince, l.keys(kept), poll.Asked,
		)
	} else {
		poll.Failure, poll.Redirected = failed.Reason, failed.Redirected
		poll.Until = l.after(failed)
	}
	if err := l.keep(ctx, last, poll); err != nil {
		return err
	}
	switch {
	case last.Failure == "" && poll.Failure != "":
		l.log.Warn(l.title+" gives no response", "error", poll.Failure)
	case last.Failure != "" && poll.Failure == "":
		l.log.Info(l.title + " responds again")
	}
	return nil
}
