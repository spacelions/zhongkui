// Package service is the flow behind zk dashboard run, the background service:
// it asks Linear for the issues of the projects that zk follows, and GitHub for
// the pull requests of its repositories, and keeps what they answer in zk's
// database, internal/store, which zk dashboard reads. It only reads from both,
// and it does not start or stop itself: zk dashboard does, through launchd.
//
// Linear is asked every 2 minutes and GitHub every minute, each by a loop of
// its own, so that one that gives no answer does not hold up the other. A loop
// looks again at once when the last look was made by an earlier service, or was
// for another list of what zk follows. What an outside service answered and the
// look itself are written in one transaction, and no transaction is under way
// while zk waits. When there is no answer, the look says why, and nothing else
// of it changes. A redirect, which the clients do not follow, is no answer
// either, and the look says that it was one, since zk dashboard stops at it. A
// look that is cut off as the service stops writes nothing.
//
// A server that says when it may be asked again is not asked before then. After
// a 429 or a 5xx without such a time, a loop waits twice as long each time, up
// to half an hour, until it gets an answer. The log, on standard error, says
// when an outside service stops answering and when it answers again.
package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/keychain"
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

// Flow runs the service. Use New; the zero value can do nothing.
type Flow struct {
	keychain keychain.Keychain
	linear   linear.Client
	github   github.Client
	version  string
	home     string
}

// Options is what New makes a Flow of.
type Options struct {
	Keychain keychain.Keychain
	Linear   linear.Client
	GitHub   github.Client
	// Version is that of this zk, and Home the value of HOME.
	Version string
	Home    string
}

// New returns a flow that asks Linear and GitHub as o says.
func New(o Options) Flow {
	return Flow{
		keychain: o.Keychain, linear: o.Linear, github: o.GitHub,
		version: o.Version, home: o.Home,
	}
}

// Run is the service: it keeps the database up to date until ctx is done, and
// fails when another service runs or the database fails. stderr is where it
// logs.
func (f Flow) Run(ctx context.Context, stderr io.Writer) (err error) {
	s, err := store.Open(ctx, f.home)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	lock, err := store.LockService(f.home)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Close()) }()
	// Only the service that holds the lock touches the log.
	fresh, err := putAside(stderr, store.LogFile(f.home))
	if err != nil {
		return err
	}
	if fresh != nil {
		stderr = fresh
		defer func() { err = errors.Join(err, fresh.Close()) }()
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	// Round drops the reading of the clock that only this process has.
	started := time.Now().Round(0)
	err = s.Started(ctx, store.Service{
		PID: os.Getpid(), Version: f.version, Started: started,
	})
	if err == nil {
		err = run(ctx, []*loop{
			{side: f.linearSide(), store: s, log: log, started: started},
			{side: f.githubSide(), store: s, log: log, started: started},
		})
	}
	if err != nil && ctx.Err() == nil {
		log.Error("zk's database failed", "error", err)
		return err
	}
	return nil
}

// run runs the loops until ctx is done, and ends them all when one fails.
func run(ctx context.Context, loops []*loop) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	failed := make([]error, len(loops))
	var wg sync.WaitGroup
	for i, l := range loops {
		wg.Go(func() {
			if failed[i] = l.run(ctx); failed[i] != nil {
				cancel()
			}
		})
	}
	wg.Wait()
	return errors.Join(failed...)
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
		look.Seen = last.Seen
	case changed || due:
		look.Asked, look.Until = now, time.Time{}
		return l.look(ctx, last, look)
	default:
		return nil
	}
	return l.store.KeepLook(ctx, l.name, look)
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
		look.Answered, look.Seen, l.wait = look.Asked, answer.seen, 0
		look.FollowedSince = followedFrom(
			look.FollowedSince, l.keys(look.Following), look.Asked,
		)
	} else {
		look.Failure, look.Seen = answer.failure.Error(), last.Seen
		look.Redirected = errors.Is(answer.failure, linear.ErrRedirect) ||
			errors.Is(answer.failure, github.ErrRedirect)
		look.Until = l.after(answer.failure)
	}
	err = l.store.KeepLook(ctx, l.name, look, answer.answers...)
	if err != nil {
		return err
	}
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
