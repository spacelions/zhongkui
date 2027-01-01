package poll

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/tracker"
)

// pause is how long a loop rests before it checks what there is to do.
const pause = time.Second

// Loop polls one outside service repeatedly and saves each of its poll
// records. Use NewTrackerLoop or NewForgeLoop; the zero value fails closed
// when Run is called.
type Loop struct {
	side     side
	followed LoadFollowing
	history  LoadHistory
	save     SaveRecord
}

// NewTrackerLoop returns a Loop that polls the tracker through ask for what
// loadFollowing reports, compares with what loadHistory reads, saves the
// tracker's poll records through save, and labels outages with service.
func NewTrackerLoop(
	ask AskTracker, loadFollowing LoadFollowing, loadHistory LoadHistory,
	save SaveRecord, service string,
) Loop {
	return Loop{
		side:     trackerSide(askTracker(ask), service),
		followed: loadFollowing,
		history:  loadHistory,
		save:     save,
	}
}

// NewForgeLoop returns a Loop that polls the forge through ask for what
// loadFollowing reports, compares with what loadHistory reads, saves the
// forge's poll records through save, and labels outages with service.
func NewForgeLoop(
	ask AskForge, loadFollowing LoadFollowing, loadHistory LoadHistory,
	save SaveRecord, service string,
) Loop {
	return Loop{
		side:     forgeSide(askForge(ask), service),
		followed: loadFollowing,
		history:  loadHistory,
		save:     save,
	}
}

// Run polls the outside service for the background service that started at
// started until ctx is done or reading or saving poll records fails. It logs
// outages and recoveries to log and sends a non-blocking signal on wake, if
// non-nil, after each saved record.
func (l Loop) Run(
	ctx context.Context, started time.Time, log *slog.Logger,
	wake chan<- struct{},
) error {
	if err := l.validate(); err != nil {
		return err
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	r := &loopRun{Loop: l, started: started, log: log, wake: wake}
	return r.run(ctx)
}

func (l Loop) validate() error {
	if l.side.ask == nil || l.followed == nil || l.history == nil ||
		l.save == nil || l.side.title == "" {
		return errors.New("poll loop is not configured")
	}
	return nil
}

// loopRun holds per-Run mutable backoff state so Loop stays safe to reuse.
type loopRun struct {
	Loop
	started time.Time
	log     *slog.Logger
	wake    chan<- struct{}
	wait    time.Duration
}

func (r *loopRun) run(ctx context.Context) error {
	for {
		// What fails as the service stops is not a failure.
		if err := r.turn(ctx); err != nil && ctx.Err() == nil {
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
func (r *loopRun) notify() {
	if r.wake == nil {
		return
	}
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// startedAt returns when the background service that runs this loop started.
func (r *loopRun) startedAt(context.Context) (time.Time, error) {
	return r.started, nil
}

// turn checks what is to be done and does it.
func (r *loopRun) turn(ctx context.Context) error {
	kept, err := read(ctx, r.followed, r.startedAt, r.history)
	if err != nil {
		return err
	}
	last := r.side.last(kept)
	keys := r.side.keys(kept)
	now := time.Now().Round(0)
	changed := !last.Started.Equal(r.started) ||
		!slices.Equal(last.Following, kept.following)
	// A last poll in the future means that the clock was set back.
	due := last.Asked.After(now) ||
		now.Sub(last.Asked) >= max(r.wait, r.side.interval)
	current := Record{
		Started:   r.started,
		Following: kept.following,
		Responded: last.Responded,
		Until:     last.Until,
		// One that is followed again is polled for the first time.
		FollowedSince: stillFollowed(last.FollowedSince, keys),
	}
	switch {
	case len(kept.following) == 0:
		if !changed && !due {
			return nil
		}
		current.Asked = now
		// While a wait lasts, why stays for what is followed next.
		if now.Before(last.Until) {
			current.Failure, current.Redirected = last.Failure, last.Redirected
		}
	case now.Before(last.Until):
		if !changed {
			return nil
		}
		current.Failure, current.Redirected = last.Failure, last.Redirected
	case changed || due:
		current.Asked, current.Until = now, time.Time{}
		return r.poll(ctx, last, current, kept)
	default:
		return nil
	}
	return r.keep(ctx, last, current)
}

// keep saves current with the later wait of last and current, then wakes
// downstream workers.
func (r *loopRun) keep(ctx context.Context, last, current Record) error {
	current.Until = laterWait(last, current)
	if err := r.save(ctx, current); err != nil {
		return err
	}
	r.notify()
	return nil
}

// poll asks the outside service about kept, lets its caller keep what it
// brought, and then saves the poll record. When saving the record fails, the
// next poll asks again from the older time and compares with what was kept.
func (r *loopRun) poll(
	ctx context.Context, last, current Record, kept snapshot,
) error {
	failed, err := r.side.ask(ctx, newAsking(current, last, r.side.names(kept)))
	// A poll that was cut off writes and logs nothing more.
	if err != nil || ctx.Err() != nil {
		return err
	}
	if failed == nil {
		current.Responded = current.Asked
		r.wait = 0
		current.FollowedSince = followedFrom(
			current.FollowedSince, r.side.keys(kept), current.Asked,
		)
	} else {
		current.Failure, current.Redirected = failed.reason, failed.redirected
		current.Until = r.after(failed)
	}
	if err := r.keep(ctx, last, current); err != nil {
		return err
	}
	switch {
	case last.Failure == "" && current.Failure != "":
		r.log.Warn(r.side.title+" gives no response", "error", current.Failure)
	case last.Failure != "" && current.Failure == "":
		r.log.Info(r.side.title + " responds again")
	}
	return nil
}

func askTracker(poll AskTracker) ask {
	if poll == nil {
		return nil
	}
	return func(ctx context.Context, a asking) (*failure, error) {
		failed, err := poll(ctx, tracker.Poll{
			Projects:     a.names,
			From:         a.from,
			ChangedSince: a.changedSince,
			Asked:        a.asked,
		})
		if err != nil || failed == nil {
			return nil, err
		}
		return &failure{
			reason:     failed.Reason,
			until:      failed.Until,
			backOff:    failed.BackOff,
			redirected: failed.Redirected,
		}, nil
	}
}

func askForge(poll AskForge) ask {
	if poll == nil {
		return nil
	}
	return func(ctx context.Context, a asking) (*failure, error) {
		watched := make(map[string]forge.Watch, len(a.from))
		for key, from := range a.from {
			watched[key] = forge.Watch{
				Followed: a.followed[key],
				From:     from,
			}
		}
		failed, err := poll(ctx, forge.Poll{
			Repositories: a.names,
			Watched:      watched,
			ChangedSince: a.changedSince,
			Asked:        a.asked,
		})
		if err != nil || failed == nil {
			return nil, err
		}
		return &failure{
			reason:     failed.Reason,
			until:      failed.Until,
			backOff:    failed.BackOff,
			redirected: failed.Redirected,
		}, nil
	}
}
