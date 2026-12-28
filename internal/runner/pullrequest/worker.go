// worker.go runs the single pull request review worker in
// internal/runner/pullrequest, started by internal/daemon alongside the
// polling loops. On startup, on each wake signal, on process exits and at each
// retry or run deadline, it reconciles orphan caches, settles active runs,
// refreshes decisions and starts eligible pull request reviews oldest first.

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

type (
	pendingCleanup struct{ repo, worktreePath, runDir string }
	settleResult   struct {
		hasLive             bool
		liveDue, recheckDue time.Time
	}
)

// Options configures a pull request Worker.
type Options struct {
	Store         store.Store
	Home, Program string
	Vendors       runner.Vendors
	Log           *slog.Logger
	Wake          chan struct{}
}

// Worker evaluates open pull requests, settles active runs and starts eligible
// reviews oldest first.
type Worker struct {
	store           store.Store
	home, program   string
	vendors         runner.Vendors
	log             *slog.Logger
	wake            chan struct{}
	diffs           *diffCache
	prepFails       map[prepKey]prepFailure
	pendingCleanups map[string]pendingCleanup
	stopWatch       chan struct{}
	stopOnce        sync.Once
	reconcile       bool
}

// NewWorker returns a pull request worker reading and writing o.Store with
// isolated bare git copies and private run workspaces kept below o.Home.
func NewWorker(o Options) *Worker {
	root := filepath.Join(o.Home, "Library", "Caches", "zk", "repositories")
	return &Worker{
		store: o.Store, home: o.Home, program: o.Program, vendors: o.Vendors,
		log: o.Log, wake: o.Wake, diffs: newDiffCache(root),
		prepFails:       map[prepKey]prepFailure{},
		pendingCleanups: map[string]pendingCleanup{},
		stopWatch:       make(chan struct{}), reconcile: true,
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
	res, err := w.settleRunning(ctx)
	if err != nil {
		return time.Time{}, err
	}
	projDue, live, liveDue, immediate, err := w.allocateLoop(
		ctx, res.hasLive, res.liveDue,
	)
	if err != nil {
		return time.Time{}, err
	}
	if immediate {
		return time.Now().UTC().Round(0), nil
	}
	due := earlierDue(earlierDue(liveDue, res.recheckDue), projDue)
	if live {
		due = earlierDue(due, time.Now().UTC().Round(0).Add(livePollInterval))
	}
	return due, nil
}

func (w *Worker) allocateLoop(
	ctx context.Context, live bool, liveDue time.Time,
) (time.Time, bool, time.Time, bool, error) {
	var lastRefused Allocation
	var projDue time.Time
	for {
		cands, due, err := w.refreshDecisions(ctx)
		if err != nil {
			return time.Time{}, live, liveDue, false, err
		}
		projDue = due
		alloc := Allocate(cands)
		if alloc.Kind == AllocateNone {
			return projDue, live, liveDue, false, nil
		}
		var refused, immediate bool
		live, liveDue, refused, immediate, err = w.stepAllocation(
			ctx, alloc, live, liveDue,
		)
		if err != nil || immediate {
			return time.Time{}, live, liveDue, immediate, err
		}
		if refused {
			if sameAllocation(alloc, lastRefused) {
				w.log.Warn("review reservation refused twice; backing off",
					"pull_request", alloc.Key, "role", alloc.Role)
				return earlierDue(projDue, recheckAt()), live, liveDue, false, nil
			}
			lastRefused = alloc
			continue
		}
		lastRefused = Allocation{}
	}
}

func (w *Worker) stepAllocation(
	ctx context.Context, alloc Allocation, live bool, liveDue time.Time,
) (bool, time.Time, bool, bool, error) {
	if alloc.Kind == AllocateNeed {
		inter, err := w.acquireForCandidate(ctx, alloc, liveDue)
		return live, liveDue, false, inter || len(w.wake) > 0, err
	}
	started, refused, inter, err := w.startAllocated(ctx, alloc, liveDue)
	if err != nil || inter {
		return live, liveDue, false, inter, err
	}
	if started {
		live = true
		nextDue := time.Now().UTC().Round(0).Add(runner.RunTimeout)
		liveDue = earlierDue(liveDue, nextDue)
	}
	return live, liveDue, refused, false, nil
}

func (w *Worker) startAllocated(
	ctx context.Context, alloc Allocation, liveDue time.Time,
) (started, refused, interrupted bool, err error) {
	opCtx, cancel := boundByDeadline(ctx, liveDue)
	defer cancel()
	started, refused, mainSHA, prepErr, dbErr := w.prepareAndStart(opCtx, alloc)
	if opCtx.Err() != nil && ctx.Err() == nil {
		return false, false, true, nil
	}
	if dbErr != nil {
		return false, false, false, dbErr
	}
	if prepErr != nil {
		w.recordPrepFailure(ctx, alloc, mainSHA, prepErr)
	}
	return started, refused, false, nil
}

func (w *Worker) settleRunning(ctx context.Context) (settleResult, error) {
	res := w.retryPendingCleanups(ctx)
	unfinished, err := store.ReadUnfinishedRuns(ctx, w.store)
	if err != nil {
		return settleResult{}, err
	}
	for _, run := range unfinished {
		if run.State != store.RunRunning {
			continue
		}
		one, err := w.settleOneRun(ctx, run)
		if err != nil {
			return settleResult{}, err
		}
		res.hasLive = res.hasLive || one.hasLive
		res.liveDue = earlierDue(res.liveDue, one.liveDue)
		res.recheckDue = earlierDue(res.recheckDue, one.recheckDue)
	}
	return res, nil
}

func (w *Worker) retryPendingCleanups(ctx context.Context) settleResult {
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
		return settleResult{}
	}
	return settleResult{hasLive: true, recheckDue: recheckAt()}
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
		if run, ok, rErr := store.ReadRun(ctx, w.store, name); rErr == nil && ok {
			repo, wt = run.Repository, run.WorktreePath
		}
		dir := filepath.Join(runner.RunsRoot(w.home), name)
		if cErr := w.cleanupRun(ctx, repo, wt, dir); cErr != nil {
			w.log.Warn("orphan run cleanup failed", "run_id", name, "error", cErr)
		}
	}
	return nil
}
