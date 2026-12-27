// This file runs the two polling loops that keep zk's database up to date with
// Linear and GitHub. Each loop sleeps between polls, backs off when a server
// asks it to wait or fails, writes each look in one transaction, and wakes the
// pull request worker whenever new state is saved.

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
)

// side is one outside service, as a loop asks it.
type side struct {
	// name is that of the look's row, and title what people call the service.
	name, title string
	interval    time.Duration
	// last picks the last look at it out of the state.
	last func(store.State) store.Look
	// keys returns the key of each thing of the service's that is followed.
	keys func([]store.Followed) []string
	// ask asks it for the look that is being made, after the one before.
	ask func(
		ctx context.Context, s store.Store, look, last store.Look,
	) (got, error)
}

// got is what came of asking an outside service.
type got struct {
	answers []store.Answer
	seen    map[string]string
	main    map[string]json.RawMessage
	// failure is why it gave no answer, or nil.
	failure error
}

// loop asks one outside service, time after time.
type loop struct {
	side
	store store.Store
	log   *slog.Logger
	// started is when this service did.
	started time.Time
	// wait is how long to leave between looks, when that is longer than usual.
	wait time.Duration
	// wake signals the pull request worker after a look commits.
	wake chan<- struct{}
}

// run takes turns until ctx is done or the database fails.
func (l *loop) run(ctx context.Context) error {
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

// notify wakes the pull request worker without blocking if a signal is already
// pending.
func (l *loop) notify() {
	if l.wake == nil {
		return
	}
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// turn looks at what is to be done, and does it.
func (l *loop) turn(ctx context.Context) error {
	state, err := store.ReadState(ctx, l.store)
	if err != nil {
		return err
	}
	last := l.last(state)
	now := time.Now().Round(0)
	changed := !last.Service.Equal(l.started) ||
		!slices.Equal(last.Following, state.Following)
	// A last look in the future means that the clock was set back.
	due := last.Asked.After(now) ||
		now.Sub(last.Asked) >= max(l.wait, l.interval)
	look := store.Look{
		Service: l.started, Following: state.Following,
		Answered: last.Answered, Until: last.Until,
		// One that is followed again is looked at for the first time.
		FollowedSince: stillFollowed(last.FollowedSince, l.keys(state.Following)),
	}
	switch {
	case len(state.Following) == 0:
		if !changed && !due {
			return nil
		}
		look.Asked = now
		// While a wait lasts, why stays for what is followed next.
		if now.Before(last.Until) {
			look.Failure, look.Redirected = last.Failure, last.Redirected
		}
	case now.Before(last.Until):
		if !changed {
			return nil
		}
		look.Failure, look.Redirected = last.Failure, last.Redirected
		look.Seen, look.Main = last.Seen, last.Main
	case changed || due:
		look.Asked, look.Until = now, time.Time{}
		return l.look(ctx, last, look)
	default:
		return nil
	}
	if err := l.store.KeepLook(ctx, l.name, look); err != nil {
		return err
	}
	l.notify()
	return nil
}

// look asks the outside service, and keeps what came of it. look is what is
// written when it answers, but for what the answer holds.
func (l *loop) look(ctx context.Context, last, look store.Look) error {
	answer, err := l.ask(ctx, l.store, look, last)
	// A look that was cut off writes and logs nothing.
	if err != nil || ctx.Err() != nil {
		return err
	}
	if answer.failure == nil {
		look.Answered, look.Seen, look.Main = look.Asked, answer.seen, answer.main
		l.wait = 0
		look.FollowedSince = followedFrom(
			look.FollowedSince, l.keys(look.Following), look.Asked,
		)
	} else {
		look.Failure = answer.failure.Error()
		look.Seen, look.Main = last.Seen, last.Main
		// github.ErrRedirect is the same error, so this finds GitHub's too.
		look.Redirected = errors.Is(answer.failure, linear.ErrRedirect)
		look.Until = l.after(answer.failure)
	}
	err = l.store.KeepLook(ctx, l.name, look, answer.answers...)
	if err != nil {
		return err
	}
	l.notify()
	switch {
	case last.Failure == "" && look.Failure != "":
		l.log.Warn(l.title+" gives no answer", "error", look.Failure)
	case last.Failure != "" && look.Failure == "":
		l.log.Info(l.title + " answers again")
	}
	return nil
}

// refusal is an error that gives the server's answer, as the clients return
// for one.
type refusal interface {
	error
	StatusCode() int
	RetryAt() time.Time
}

// after returns when failure says to ask again, or the zero time, and then
// makes the wait longer for a server that is asked too often or is broken.
func (l *loop) after(failure error) time.Time {
	refused, ok := errors.AsType[refusal](failure)
	if !ok {
		return time.Time{}
	}
	if at := refused.RetryAt(); !at.IsZero() {
		return at
	}
	code := refused.StatusCode()
	if code == tooManyRequests || code >= serverError {
		l.wait = min(2*max(l.wait, l.interval), longestWait)
	}
	return time.Time{}
}
