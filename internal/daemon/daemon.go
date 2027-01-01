// Package daemon is zk's background service. Run is the service itself,
// behind zk dashboard run: lock.go holds the service lock, log.go manages the
// service log, and record.go is the service's record, which Run keeps through
// the RecordStore that cmd/zk hands it. Run runs the tracker and forge poll
// loops (internal/poll) alongside the pull request review worker
// (internal/runner/pullrequest) against zk's database, internal/store. It
// only reads from outside APIs. EnsureRunning and Stop, in supervisor.go,
// start and stop it through the Supervisor that cmd/zk hands it, which on
// macOS is internal/daemon/launchd.
//
// It guarantees:
//
//   - at most one service runs: the one that holds the lock;
//   - the running service is the lock holder that its record names, and it
//     counts only when it is of this version of zk;
//   - EnsureRunning starts a service only when none of this version runs,
//     and replaces one of another version;
//   - EnsureRunning returns only after that service has polled both the
//     tracker and the forge for all that zk follows now, or fails after 2
//     minutes, naming the log;
//   - Stop returns once the service has ended, and leaves nothing that would
//     start it again;
//   - the Supervisor is handed the command and the tools, since it passes on
//     nothing from the shell.
//
// Persistence guarantees enforced by internal/daemon/sqlite against the real
// database schema:
//
//   - zk keeps one record, of the service that runs or ran last, replacing
//     it each time a service starts;
//   - a missing record loads as the zero Record;
//   - saving the zero Record is refused with ErrRecord;
//   - a record that cannot be read fails closed, naming the record;
//   - what other parts of zk keep is neither read nor changed.
package daemon

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/spacelions/zhongkui/internal/poll"
	"github.com/spacelions/zhongkui/internal/runner/pullrequest"
	"github.com/spacelions/zhongkui/internal/store"
)

// How often the service asks each outside service.
const (
	TrackerInterval = poll.TrackerInterval
	ForgeInterval   = poll.ForgeInterval
)

// RunPoll polls one outside service repeatedly until ctx is done.
type RunPoll func(
	ctx context.Context, started time.Time, log *slog.Logger,
	wake chan<- struct{},
) error

// Flow runs the service. Use New; the zero value can do nothing.
type Flow struct {
	tracker, forge RunPoll
	standings      pullrequest.ReadPollStandings
	followed       pullrequest.LoadFollowing
	issues         pullrequest.LoadIssues
	pullRequests   pullrequest.PullRequests
	store          store.Store
	version        string
	home           string
	supervisor     Supervisor
	progress       ReadPollProgress
	executable     string
	records        RecordStore
}

// Options is what New makes a Flow of.
type Options struct {
	// Tracker and Forge poll each service and keep the record of each poll.
	Tracker, Forge RunPoll
	// Standings reads how what zk knows from each service stands, and
	// Followed what zk follows, for the review runner.
	Standings pullrequest.ReadPollStandings
	Followed  pullrequest.LoadFollowing
	// Issues and PullRequests read what was kept of the tracker and of the
	// forge.
	Issues       pullrequest.LoadIssues
	PullRequests pullrequest.PullRequests
	// Store is zk's database, which Run opens and closes.
	Store store.Store
	// Version is that of this zk, and Home the value of HOME.
	Version string
	Home    string
	// Supervisor keeps the service running, and stops it.
	Supervisor Supervisor
	// Progress reads how far the service's polls have come.
	Progress ReadPollProgress
	// Executable is the path of this zk, which the service runs.
	Executable string
	// Records keeps the service's record: Run saves it, and EnsureRunning
	// reads it.
	Records RecordStore
}

// New returns a flow that asks the tracker and the forge as o says.
func New(o Options) Flow {
	return Flow{
		tracker: o.Tracker, forge: o.Forge, standings: o.Standings,
		followed: o.Followed, issues: o.Issues,
		pullRequests: o.PullRequests, store: o.Store, version: o.Version,
		home: o.Home, supervisor: o.Supervisor, progress: o.Progress,
		executable: o.Executable, records: o.Records,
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
	lock, err := lockService(f.home)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Close()) }()
	// Only the service that holds the lock touches the log.
	fresh, err := putAside(stderr, logFile(f.home))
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
	record, err := NewRecord(os.Getpid(), f.version, started)
	if err == nil {
		err = f.records.Save(ctx, record)
	}
	if err == nil {
		wake := make(chan struct{}, 1)
		polls := func(runPoll RunPoll) func(context.Context) error {
			return func(ctx context.Context) error {
				return runPoll(ctx, started, log, wake)
			}
		}
		worker := pullrequest.NewWorker(s, pullrequest.Reads{
			PullRequests: f.pullRequests, Issues: f.issues,
			Standings: f.standings, Followed: f.followed,
		}, f.home, log, wake)
		err = run(ctx, polls(f.tracker), polls(f.forge), worker.Run)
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
