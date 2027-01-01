// worker.go runs the single pull request review worker in
// internal/runner/pullrequest, started by internal/daemon alongside the
// polling loops. On startup, on each wake signal and at each retry deadline,
// it reads zk's own snapshot and what each door keeps, visits open pull
// requests oldest first, fetches diffs on demand, re-reads after each fetch,
// and saves the resulting review decisions without starting AI or posting.

package pullrequest

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"time"

	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/poll"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker"
	"github.com/spacelions/zhongkui/internal/workflow"
)

// LoadFollowing loads what zk follows now.
type LoadFollowing func(ctx context.Context) (follow.List, error)

// ReadPollStandings reads how what zk knows from each outside service stands.
type ReadPollStandings func(ctx context.Context) (poll.Standings, error)

// LoadIssues reads the kept tracker issues of projects.
type LoadIssues func(
	ctx context.Context, projects []string,
) ([]tracker.Issue, error)

// PullRequests reads kept pull requests and main-branch summaries.
type PullRequests interface {
	Open(ctx context.Context, repositories []string) ([]forge.PullRequest, error)
	One(
		ctx context.Context, repository string, number int,
	) (forge.PullRequest, bool, error)
	MainBranches(ctx context.Context) (forge.MainBranches, error)
}

// Worker evaluates open pull requests and saves their review decisions.
type Worker struct {
	store              store.Store
	pullRequests       PullRequests
	issues             LoadIssues
	standings          ReadPollStandings
	followed           LoadFollowing
	log                *slog.Logger
	wake               <-chan struct{}
	diffs              *diffCache
	mainBranchesWarned bool
}

// Reads are the reads a worker makes of what others keep.
type Reads struct {
	// PullRequests reads the kept pull requests, Issues the kept issues,
	// Standings how what zk knows from each outside service stands, and
	// Followed what zk follows.
	PullRequests PullRequests
	Issues       LoadIssues
	Standings    ReadPollStandings
	Followed     LoadFollowing
}

// NewWorker returns a pull request decision worker reading and writing s,
// reading what others keep through reads, with isolated bare git copies kept
// below home.
func NewWorker(
	s store.Store, reads Reads, home string, log *slog.Logger,
	wake <-chan struct{},
) *Worker {
	root := filepath.Join(home, "Library", "Caches", "zk", "repositories")
	return &Worker{
		store: s, pullRequests: reads.PullRequests, issues: reads.Issues,
		standings: reads.Standings, followed: reads.Followed,
		log: log, wake: wake, diffs: newDiffCache(root),
	}
}

// Run evaluates open pull requests on startup and whenever wake fires or a
// worker-owned retry deadline arrives, stopping cleanly when ctx is done.
func (w *Worker) Run(ctx context.Context) error {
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

type diffAttempt struct{ key, head string }

// sweep reads zk's own snapshot and what each door keeps, evaluates open pull
// requests oldest first, fetches missing diffs on demand, and saves any
// decision changes.
func (w *Worker) sweep(ctx context.Context) (time.Time, error) {
	select {
	case <-w.wake:
	default:
	}
	attempted := map[diffAttempt]bool{}
	for {
		cands, due, err := w.refreshDecisions(ctx)
		if err != nil {
			return time.Time{}, err
		}
		need, ok := firstMissingDiff(cands, attempted)
		if !ok {
			return due, nil
		}
		attempted[diffAttempt{need.Key, need.Decision.Input.Head}] = true
		if err := w.acquireDiff(ctx, need); err != nil {
			return time.Time{}, err
		}
		if len(w.wake) > 0 {
			_, due, err = w.refreshDecisions(ctx)
			return due, err
		}
	}
}

func (w *Worker) acquireDiff(ctx context.Context, c Candidate) error {
	pull, found, pullErr := w.pullRequests.One(ctx, c.Repository, c.Number)
	branches, branchesErr := w.pullRequests.MainBranches(ctx)
	if pullErr == nil &&
		(branchesErr == nil || errors.Is(branchesErr, forge.ErrMainBranches)) &&
		w.skipDamagedMainBranches(branchesErr) {
		return nil
	}
	branch := branches.Of(c.Repository)
	err := errors.Join(pullErr, branchesErr)
	if err != nil || !found || branch.SHA == "" || pull.Head == "" {
		return err
	}
	return w.fetchDiff(ctx, diffTarget{
		c.Key, c.Repository, branch.SHA, pull.Head,
	})
}

func (w *Worker) skipDamagedMainBranches(err error) bool {
	if err == nil {
		w.mainBranchesWarned = false
		return false
	}
	if !w.mainBranchesWarned {
		w.mainBranchesWarned = true
		w.log.Warn(
			"stored main-branch data is damaged; waiting for forge poll",
			"error", err,
		)
	}
	return true
}

func workerDue(now time.Time, dec assemblepullrequest.Decision) time.Time {
	if !dec.HasInput {
		return time.Time{}
	}
	var earliest time.Time
	for _, a := range dec.Actions {
		if a.Due.After(now) {
			earliest = earlierDue(earliest, a.Due)
		}
	}
	return earliest
}

func earlierDue(a, b time.Time) time.Time {
	if a.IsZero() || (!b.IsZero() && b.Before(a)) {
		return b
	}
	return a
}

func (w *Worker) fetchDiff(ctx context.Context, target diffTarget) error {
	err := w.diffs.acquire(ctx, target)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		w.log.Warn(
			"git diff fetch failed",
			"pull_request", target.pullRequestKey, "error", err,
		)
	}
	return nil
}

func firstMissingDiff(
	cands []Candidate, attempted map[diffAttempt]bool,
) (Candidate, bool) {
	for _, c := range cands {
		if needsDiff(c.Decision) &&
			!attempted[diffAttempt{c.Key, c.Decision.Input.Head}] {
			return c, true
		}
	}
	return Candidate{}, false
}

func needsDiff(dec assemblepullrequest.Decision) bool {
	return slices.ContainsFunc(dec.Actions, func(a workflow.Action) bool {
		return a.Kind == workflow.ActionNeed
	})
}
