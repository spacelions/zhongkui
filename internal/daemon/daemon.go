// Package daemon is the flow behind zk dashboard run, the background service:
// it asks Linear for the issues of the projects that zk follows, and GitHub for
// the pull requests of its repositories, and keeps what they answer in zk's
// database, internal/store, which zk dashboard reads. Alongside the two poll
// loops, a single worker evaluates open pull requests and saves their review
// decisions. The service only reads from both APIs, and it does not start or
// stop itself: zk dashboard does, through launchd.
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
package daemon

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/spacelions/zhongkui/internal/daemon/pullrequest"
	"github.com/spacelions/zhongkui/internal/github"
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
	linear  linear.Client
	github  github.Client
	version string
	home    string
}

// Options is what New makes a Flow of.
type Options struct {
	Linear linear.Client
	GitHub github.Client
	// Version is that of this zk, and Home the value of HOME.
	Version string
	Home    string
}

// New returns a flow that asks Linear and GitHub as o says.
func New(o Options) Flow {
	return Flow{
		linear: o.Linear, github: o.GitHub,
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
		wake := make(chan struct{}, 1)
		lin := &loop{
			side: f.linearSide(), store: s, log: log,
			started: started, wake: wake,
		}
		hub := &loop{
			side: f.githubSide(), store: s, log: log,
			started: started, wake: wake,
		}
		worker := pullrequest.NewWorker(s, f.home, log, wake)
		err = run(ctx, lin.run, hub.run, worker.Run)
	}
	if err != nil && ctx.Err() == nil {
		log.Error("zk's database failed", "error", err)
		return err
	}
	return nil
}

// run runs all background loops until ctx is done, ending the rest when one
// fails.
func run(
	ctx context.Context, workers ...func(context.Context) error,
) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	failed := make([]error, len(workers))
	var wg sync.WaitGroup
	for i, work := range workers {
		wg.Go(func() {
			if failed[i] = work(ctx); failed[i] != nil {
				cancel()
			}
		})
	}
	wg.Wait()
	return errors.Join(failed...)
}
