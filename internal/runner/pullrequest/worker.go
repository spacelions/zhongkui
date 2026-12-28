// worker.go runs the single pull request review worker in
// internal/runner/pullrequest, started by internal/daemon alongside the
// polling loops. On startup, on each wake signal, on process exits and at each
// retry or run deadline, it reconciles orphan caches, settles active runs,
// reads machine-local concurrency settings, refreshes decisions and fills free
// concurrent slots oldest first.

package pullrequest

import (
	"context"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/spacelions/zhongkui/internal/agy"
	"github.com/spacelions/zhongkui/internal/assemble"
	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/runner"
	"github.com/spacelions/zhongkui/internal/store"
)

const livePollInterval = 5 * time.Second

// Worker evaluates open pull requests, settles active runs and fills free
// review slots oldest first.
type Worker struct {
	store     store.Store
	home      string
	program   string
	log       *slog.Logger
	wake      chan struct{}
	diffs     *diffCache
	prepFails map[prepKey]prepFailure
	mu        sync.Mutex
	sessions  map[string]*agy.PendingSession
	stopWatch chan struct{}
	stopOnce  sync.Once
	reconcile bool
}

// NewWorker returns a pull request worker reading and writing s with isolated
// bare git copies and private run workspaces kept below home.
func NewWorker(
	s store.Store, home, program string, log *slog.Logger, wake chan struct{},
) *Worker {
	root := filepath.Join(home, "Library", "Caches", "zk", "repositories")
	return &Worker{
		store: s, home: home, program: program, log: log, wake: wake,
		diffs: newDiffCache(root), prepFails: map[prepKey]prepFailure{},
		sessions:  map[string]*agy.PendingSession{},
		stopWatch: make(chan struct{}), reconcile: true,
	}
}

// Run settles active runs and evaluates open pull requests on startup, on
// wake signals, on process exits and at retry or run deadlines until ctx ends.
func (w *Worker) Run(ctx context.Context) error {
	defer w.stopOnce.Do(func() { close(w.stopWatch) })
	for {
		due, err := w.sweep(ctx)
		if err != nil && ctx.Err() == nil {
			return err
		}
		if !w.wait(ctx, due) {
			return nil
		}
	}
}

func (w *Worker) notify() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *Worker) releaseSession(runID string, pending *agy.PendingSession) {
	if err := pending.Release(); err != nil {
		w.log.Warn("review release failed", "run_id", runID, "error", err)
	}
}

func (w *Worker) watchSession(runID string, pending *agy.PendingSession) {
	w.mu.Lock()
	w.sessions[runID] = pending
	w.mu.Unlock()
	go func() {
		select {
		case <-pending.Done():
			w.notify()
		case <-w.stopWatch:
		}
	}()
}

func (w *Worker) forgetSession(runID string) {
	w.mu.Lock()
	delete(w.sessions, runID)
	w.mu.Unlock()
}

func (w *Worker) wait(ctx context.Context, due time.Time) bool {
	if ctx.Err() != nil {
		return false
	}
	var ticks <-chan time.Time
	if !due.IsZero() {
		timer := time.NewTimer(max(time.Until(due), 0))
		defer timer.Stop()
		ticks = timer.C
	}
	select {
	case <-ctx.Done():
		return false
	case <-w.wake:
		return true
	case <-ticks:
		return true
	}
}

func (w *Worker) sweep(ctx context.Context) (time.Time, error) {
	select {
	case <-w.wake:
	default:
	}
	if w.reconcile {
		w.reconcile = false
		if err := w.reconcileOrphanCache(ctx); err != nil {
			return time.Time{}, err
		}
	}
	live, liveDue, err := w.settleRunning(ctx)
	if err != nil {
		return time.Time{}, err
	}
	maxLiveRuns := w.readMaxConcurrent()
	projDue, live, liveDue, immediate, err := w.allocateLoop(
		ctx, maxLiveRuns, live, liveDue,
	)
	if err != nil {
		return time.Time{}, err
	}
	if immediate {
		return time.Now().UTC().Round(0), nil
	}
	due := earlierDue(liveDue, projDue)
	if live > 0 {
		due = earlierDue(due, time.Now().UTC().Round(0).Add(livePollInterval))
	}
	return due, nil
}

func (w *Worker) readMaxConcurrent() int {
	cfg, err := runner.ReadLocalConfig(w.home)
	if err != nil {
		w.log.Warn("invalid local config.toml; pausing new reviews",
			"path", runner.LocalConfigPath(w.home), "error", err)
		return 0
	}
	return cfg.Reviews.MaxConcurrent
}

func (w *Worker) allocateLoop(
	ctx context.Context, maxLiveRuns, live int, liveDue time.Time,
) (
	projDue time.Time, outLive int, outDue time.Time,
	immediate bool, err error,
) {
	for {
		cands, due, err := w.refreshDecisions(ctx)
		if err != nil {
			return time.Time{}, live, liveDue, false, err
		}
		projDue = due
		alloc := Allocate(maxLiveRuns, live, cands)
		if alloc.Kind == AllocateNone {
			return projDue, live, liveDue, false, nil
		}
		live, liveDue, immediate, err = w.stepAllocation(
			ctx, alloc, maxLiveRuns, live, liveDue,
		)
		if err != nil || immediate {
			return time.Time{}, live, liveDue, immediate, err
		}
	}
}

func (w *Worker) stepAllocation(
	ctx context.Context, alloc Allocation,
	maxLiveRuns, live int, liveDue time.Time,
) (int, time.Time, bool, error) {
	if alloc.Kind == AllocateNeed {
		interrupted, err := w.acquireForCandidate(ctx, alloc, liveDue)
		return live, liveDue, interrupted || len(w.wake) > 0, err
	}
	started, interrupted, err := w.startAllocated(
		ctx, alloc, maxLiveRuns, liveDue,
	)
	if err != nil || interrupted {
		return live, liveDue, interrupted, err
	}
	if started {
		live++
		liveDue = earlierDue(
			liveDue, time.Now().UTC().Round(0).Add(runner.RunTimeout),
		)
	}
	return live, liveDue, false, nil
}

func (w *Worker) startAllocated(
	ctx context.Context, alloc Allocation, maxLiveRuns int, liveDue time.Time,
) (started, interrupted bool, err error) {
	opCtx, cancel := boundByDeadline(ctx, liveDue)
	defer cancel()
	started, prepErr, dbErr := w.prepareAndStart(opCtx, alloc, maxLiveRuns)
	if opCtx.Err() != nil && ctx.Err() == nil {
		return false, true, nil
	}
	if dbErr != nil {
		return false, false, dbErr
	}
	if prepErr != nil {
		w.recordPrepFailure(ctx, alloc, prepErr)
	}
	return started, false, nil
}

func (w *Worker) reconcileOrphanCache(ctx context.Context) error {
	unfinished, err := store.ReadUnfinishedRuns(ctx, w.store)
	if err != nil {
		return err
	}
	live := map[string]bool{}
	for _, r := range unfinished {
		if r.State == store.RunRunning {
			live[r.ID] = true
		}
	}
	names, err := runner.ListRunDirs(w.home)
	if err != nil {
		w.log.Warn("cannot inspect run cache root", "error", err)
		return nil
	}
	for _, name := range names {
		if live[name] {
			continue
		}
		repo, wt := "", ""
		if run, found, rErr := store.ReadRun(ctx, w.store, name); rErr == nil &&
			found {
			repo, wt = run.Repository, run.WorktreePath
		}
		dir := filepath.Join(runner.RunsRoot(w.home), name)
		if cErr := w.cleanupRun(ctx, repo, wt, dir); cErr != nil {
			w.log.Warn("orphan run cleanup failed", "run_id", name, "error", cErr)
		}
	}
	return nil
}

func (w *Worker) runCancelled(
	ctx context.Context, run store.Run,
) (bool, string, error) {
	snap, err := store.ReadPullRequestSnapshot[
		linear.Issue, github.PullRequest,
	](ctx, w.store, run.Repository, run.Number, linkedIdentifier)
	if err != nil {
		return false, "", err
	}
	absent := assemblepullrequest.DiffFact{Presence: assemble.Absent}
	facts, err := buildFacts(snap, run.Repository, run.Number, nil, absent)
	if err != nil {
		return false, "", err
	}
	if ended, reason := assemblepullrequest.CheckEnded(facts); ended {
		return true, reason, nil
	}
	if facts.GitHubLook.Current && facts.HeadSHA != "" &&
		facts.HeadSHA != run.HeadSHA {
		return true, "head commit changed", nil
	}
	_, crit, _ := assemblepullrequest.ResolveCriteria(
		facts.Title, facts.LinearLook, facts.Issue,
	)
	if crit.Presence == assemble.Known && crit.Value.Text != run.Criteria {
		return true, "acceptance criteria changed", nil
	}
	return false, "", nil
}
