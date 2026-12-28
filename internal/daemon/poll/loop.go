// Package poll periodically polls Linear and GitHub for the projects and
// repositories that zk follows, stores their raw observations and detected
// changes in zk's database, and wakes downstream workers whenever a look
// commits. It only reads from both APIs and never runs reviews or git.
package poll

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

// How often the service asks each outside service.
const (
	LinearInterval = 2 * time.Minute
	GitHubInterval = time.Minute
)

const (
	// pause is how long a loop rests before it looks at what there is to do.
	pause = time.Second
	// longestWait is as far as the wait between refused looks grows.
	longestWait = 30 * time.Minute
)

// The statuses of a server that is asked too often, and the lowest of one that
// is broken. They are HTTP's, and only the outside-world packages import that.
const (
	tooManyRequests = 429
	serverError     = 500
)

// Options is the shared state a polling loop needs to write looks and wake
// downstream workers.
type Options struct {
	Store   store.Store
	Log     *slog.Logger
	Started time.Time
	Wake    chan<- struct{}
}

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

// Loop asks one outside service, time after time.
type Loop struct {
	side
	store store.Store
	log   *slog.Logger
	// started is when this service did.
	started time.Time
	// wait is how long to leave between looks, when that is longer than usual.
	wait time.Duration
	// wake signals downstream workers after a look commits.
	wake chan<- struct{}
}

func newLoop(s side, o Options) *Loop {
	return &Loop{
		side: s, store: o.Store, log: o.Log, started: o.Started, wake: o.Wake,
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

// turn looks at what is to be done, and does it.
func (l *Loop) turn(ctx context.Context) error {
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
func (l *Loop) look(ctx context.Context, last, look store.Look) error {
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
func (l *Loop) after(failure error) time.Time {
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
