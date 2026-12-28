// worker.go runs the single pull request review worker in
// internal/runner/pullrequest, started by internal/daemon alongside the
// polling loops. On startup, on each wake signal and at each retry deadline,
// it reads unified database snapshots, visits open pull requests oldest first,
// fetches diffs on demand, re-reads after each fetch, and saves the resulting
// review decisions without starting AI or posting.

package pullrequest

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"time"

	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/workflow"
)

// Worker evaluates open pull requests and saves their review decisions.
type Worker struct {
	store        store.Store
	pullRequests github.PullRequestsQuery
	issues       linear.IssuesQuery
	log          *slog.Logger
	wake         <-chan struct{}
	diffs        *diffCache
}

// NewWorker returns a pull request decision worker reading and writing s,
// reading the kept pull requests through pullRequests and the kept issues
// through issues, with isolated bare git copies kept below home.
func NewWorker(
	s store.Store, pullRequests github.PullRequestsQuery,
	issues linear.IssuesQuery, home string, log *slog.Logger,
	wake <-chan struct{},
) *Worker {
	root := filepath.Join(home, "Library", "Caches", "zk", "repositories")
	return &Worker{
		store: s, pullRequests: pullRequests, issues: issues, log: log,
		wake:  wake,
		diffs: newDiffCache(root),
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

// sweep reads unified database snapshots, evaluates open pull requests oldest
// first, fetches missing diffs on demand, and saves any decision changes.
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
	branches := github.MainBranches{}
	snap, err := store.ReadPullRequestSnapshot[
		linear.Issue, github.PullRequest,
	](ctx, w.store, c.Repository, c.Number, store.PullRequestReads[
		linear.Issue, github.PullRequest,
	]{
		PullRequest:  w.pullRequests.OneWithMainBranch(branches),
		IdentifierOf: linkedIdentifier, Issues: w.issues.Named,
	})
	branch := branches.Of(c.Repository)
	if err != nil || !snap.Found || branch.SHA == "" ||
		snap.PullRequest.Head == "" {
		return err
	}
	return w.fetchDiff(ctx, diffTarget{
		c.Key, c.Repository, branch.SHA, snap.PullRequest.Head,
	})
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

func linkedIdentifier(p github.PullRequest) string {
	ref := assemblepullrequest.ExtractIssueID(p.Title)
	if ref.Kind != assemblepullrequest.IssueFound {
		return ""
	}
	return ref.Identifier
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
