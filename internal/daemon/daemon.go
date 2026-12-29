// Package daemon is the thin background service shell behind zk dashboard run:
// daemon.go and log.go hold the service lock and manage the service log, and
// run the Linear and GitHub polling loops (internal/daemon/poll) alongside the
// pull request review worker (internal/runner/pullrequest) against zk's
// database, internal/store. It only reads from outside APIs, and it does not
// start or stop itself: zk dashboard does, through launchd.
package daemon

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/spacelions/zhongkui/internal/daemon/poll"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/runner/pullrequest"
	"github.com/spacelions/zhongkui/internal/store"
)

// How often the service asks each outside service.
const (
	LinearInterval = poll.LinearInterval
	GitHubInterval = poll.GitHubInterval
)

// Flow runs the service. Use New; the zero value can do nothing.
type Flow struct {
	linear       linear.PollCommand
	issues       linear.IssuesQuery
	poll         github.PollCommand
	pullRequests github.PullRequestsQuery
	store        store.Store
	version      string
	home         string
}

// Options is what New makes a Flow of.
type Options struct {
	// Linear polls Linear, and Issues reads what was kept of it.
	Linear linear.PollCommand
	Issues linear.IssuesQuery
	// Poll polls GitHub, and PullRequests reads what was kept of it.
	Poll         github.PollCommand
	PullRequests github.PullRequestsQuery
	// Store is zk's database, which Run opens and closes.
	Store store.Store
	// Version is that of this zk, and Home the value of HOME.
	Version string
	Home    string
}

// New returns a flow that asks Linear and GitHub as o says.
func New(o Options) Flow {
	return Flow{
		linear: o.Linear, issues: o.Issues, poll: o.Poll,
		pullRequests: o.PullRequests, store: o.Store, version: o.Version,
		home: o.Home,
	}
}

// Run is the service: it keeps the database up to date until ctx is done, and
// fails when another service runs or the database fails. stderr is where it
// logs.
func (f Flow) Run(ctx context.Context, stderr io.Writer) (err error) {
	s := f.store
	if err := s.Open(ctx); err != nil {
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
		pollOpts := poll.Options{
			Store: s, Log: log, Started: started, Wake: wake,
		}
		lin := poll.NewLinear(f.linear, pollOpts)
		hub := poll.NewGitHub(f.poll, pollOpts)
		worker := pullrequest.NewWorker(
			s, f.pullRequests, f.issues, f.home, log, wake,
		)
		err = run(ctx, lin.Run, hub.Run, worker.Run)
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
