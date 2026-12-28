// worker.go runs the single pull request review worker in
// internal/runner/pullrequest, started by internal/daemon alongside the
// polling loops. On startup, on each wake signal, on process exits and at each
// retry or run deadline, it reconciles orphan caches, settles active runs,
// refreshes decisions and fills free concurrent slots oldest first.

package pullrequest

import (
	"context"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/spacelions/zhongkui/internal/runner"
	"github.com/spacelions/zhongkui/internal/store"
)

const livePollInterval = 5 * time.Second

type pendingCleanup struct{ repo, worktreePath, runDir string }

// Worker evaluates open pull requests, settles active runs and fills free
// review slots oldest first.
type Worker struct {
	store           store.Store
	home            string
	program         string
	log             *slog.Logger
	wake            chan struct{}
	diffs           *diffCache
	prepFails       map[prepKey]prepFailure
	pendingCleanups map[string]pendingCleanup
	stopWatch       chan struct{}
	stopOnce        sync.Once
	reconcile       bool
}

// NewWorker returns a pull request worker reading and writing s with isolated
// bare git copies and private run workspaces kept below home.
func NewWorker(
	s store.Store, home, program string, log *slog.Logger, wake chan struct{},
) *Worker {
	root := filepath.Join(home, "Library", "Caches", "zk", "repositories")
	return &Worker{
		store: s, home: home, program: program, log: log, wake: wake,
		diffs:           newDiffCache(root),
		prepFails:       map[prepKey]prepFailure{},
		pendingCleanups: map[string]pendingCleanup{},
		stopWatch:       make(chan struct{}),
		reconcile:       true,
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

func (w *Worker) releaseSession(runID string, pending *runner.PendingSession) {
	if err := pending.Release(); err != nil {
		w.log.Warn("review release failed", "run_id", runID, "error", err)
	}
}

func (w *Worker) watchSession(pending *runner.PendingSession) {
	go func() {
		select {
		case <-pending.Done():
			w.notify()
		case <-w.stopWatch:
		}
	}()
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
	projDue, live, liveDue, immediate, err := w.allocateLoop(
		ctx, runner.MaxConcurrentRuns, live, liveDue,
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

func (w *Worker) allocateLoop(
	ctx context.Context, maxLiveRuns, live int, liveDue time.Time,
) (
	projDue time.Time, outLive int, outDue time.Time,
	immediate bool, err error,
) {
	var lastRefused Allocation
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
		var refused bool
		live, liveDue, refused, immediate, err = w.stepAllocation(
			ctx, alloc, maxLiveRuns, live, liveDue,
		)
		if err != nil || immediate {
			return time.Time{}, live, liveDue, immediate, err
		}
		if refused {
			if sameAllocation(alloc, lastRefused) {
				w.log.Warn("review reservation refused twice; backing off",
					"pull_request", alloc.Key, "role", alloc.Role)
				return earlierDue(
					projDue, time.Now().UTC().Round(0).Add(survivorRecheck),
				), live, liveDue, false, nil
			}
			lastRefused = alloc
			continue
		}
		lastRefused = Allocation{}
	}
}

func (w *Worker) stepAllocation(
	ctx context.Context, alloc Allocation,
	maxLiveRuns, live int, liveDue time.Time,
) (outLive int, outDue time.Time, refused, immediate bool, err error) {
	if alloc.Kind == AllocateNeed {
		interrupted, err := w.acquireForCandidate(ctx, alloc, liveDue)
		return live, liveDue, false, interrupted || len(w.wake) > 0, err
	}
	started, refused, interrupted, err := w.startAllocated(
		ctx, alloc, maxLiveRuns, liveDue,
	)
	if err != nil || interrupted {
		return live, liveDue, false, interrupted, err
	}
	if started {
		live++
		liveDue = earlierDue(
			liveDue, time.Now().UTC().Round(0).Add(runner.RunTimeout),
		)
	}
	return live, liveDue, refused, false, nil
}

func (w *Worker) startAllocated(
	ctx context.Context, alloc Allocation, maxLiveRuns int, liveDue time.Time,
) (started, refused, interrupted bool, err error) {
	opCtx, cancel := boundByDeadline(ctx, liveDue)
	defer cancel()
	started, refused, prepErr, dbErr := w.prepareAndStart(
		opCtx, alloc, maxLiveRuns,
	)
	if opCtx.Err() != nil && ctx.Err() == nil {
		return false, false, true, nil
	}
	if dbErr != nil {
		return false, false, false, dbErr
	}
	if prepErr != nil {
		w.recordPrepFailure(ctx, alloc, prepErr)
	}
	return started, refused, false, nil
}

func (w *Worker) settleRunning(
	ctx context.Context,
) (liveCount int, nearest time.Time, err error) {
	liveCount, nearest = w.retryPendingCleanups(ctx)
	unfinished, err := store.ReadUnfinishedRuns(ctx, w.store)
	if err != nil {
		return 0, time.Time{}, err
	}
	for _, run := range unfinished {
		if run.State != store.RunRunning {
			continue
		}
		live, dl, err := w.settleOneRun(ctx, run)
		if err != nil {
			return 0, time.Time{}, err
		}
		if live {
			liveCount++
			nearest = earlierDue(nearest, dl)
		}
	}
	return liveCount, nearest, nil
}

func (w *Worker) retryPendingCleanups(ctx context.Context) (int, time.Time) {
	for id, pc := range w.pendingCleanups {
		if err := w.cleanupRun(
			context.WithoutCancel(ctx), pc.repo, pc.worktreePath, pc.runDir,
		); err != nil {
			w.log.Warn("pending review cleanup retry failed",
				"run_id", id, "error", err)
			continue
		}
		delete(w.pendingCleanups, id)
	}
	if len(w.pendingCleanups) == 0 {
		return 0, time.Time{}
	}
	return len(w.pendingCleanups), time.Now().UTC().Round(0).Add(survivorRecheck)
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
