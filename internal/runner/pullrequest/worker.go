// worker.go runs the single pull request review worker in
// internal/runner/pullrequest, started by internal/daemon alongside the
// polling loops. On startup, on each wake signal and at each retry deadline,
// it reads short database snapshots, visits open pull requests oldest first,
// fetches diffs on demand, re-reads any pull request that changes during a
// fetch, and saves the resulting review decisions without starting AI or
// posting.

package pullrequest

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/assemble"
	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/workflow"
)

// Worker evaluates open pull requests and saves their review decisions.
type Worker struct {
	store store.Store
	log   *slog.Logger
	wake  <-chan struct{}
	diffs *diffCache
}

type examined struct {
	decision store.ReviewDecision
	due      time.Time
	drop     bool
	fetched  bool
}

// NewWorker returns a pull request decision worker reading and writing s with
// isolated bare git copies kept below home.
func NewWorker(
	s store.Store, home string, log *slog.Logger, wake <-chan struct{},
) *Worker {
	root := filepath.Join(home, "Library", "Caches", "zk", "repositories")
	return &Worker{store: s, log: log, wake: wake, diffs: newDiffCache(root)}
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

// sweep visits open pull requests oldest first and saves any decision changes.
func (w *Worker) sweep(ctx context.Context) (time.Time, error) {
	select {
	case <-w.wake:
	default:
	}
	view, pulls, err := store.ReadList[linear.Issue, github.PullRequest](
		ctx, w.store,
	)
	if err != nil {
		return time.Time{}, err
	}
	slices.SortFunc(pulls, func(a, b github.PullRequest) int {
		return cmp.Or(
			a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.Key(), b.Key()),
		)
	})
	merged, openKeys := activeDecisions(view.Reviews, pulls)
	for k := range w.diffs.failures {
		if !openKeys[k] {
			delete(w.diffs.failures, k)
		}
	}
	var earliest time.Time
	for _, p := range pulls {
		key := p.Key()
		res, err := w.examinePullRequest(
			ctx, p.Repository.NameWithOwner, p.Number, merged[key],
		)
		if err != nil {
			return time.Time{}, err
		}
		if res.drop {
			delete(merged, key)
		} else {
			merged[key] = res.decision
		}
		earliest = earlierDue(earliest, res.due)
		if res.fetched && len(w.wake) > 0 {
			break
		}
	}
	return earliest, w.persist(ctx, view.Reviews, merged)
}

func (w *Worker) examinePullRequest(
	ctx context.Context, repo string, number int, prev store.ReviewDecision,
) (examined, error) {
	fetched := false
	for {
		snap, err := store.ReadPullRequestSnapshot[
			linear.Issue, github.PullRequest,
		](ctx, w.store, repo, number, linkedIdentifier)
		if err != nil {
			return examined{}, err
		}
		now := time.Now().UTC().Round(0)
		absent := assemblepullrequest.DiffFact{Presence: assemble.Absent}
		facts, err := buildFacts(snap, repo, number, absent)
		if err != nil {
			return examined{}, err
		}
		target := diffTarget{
			pullRequestKey(facts.Repository, number), facts.Repository,
			facts.MainSHA, facts.HeadSHA,
		}
		facts.Diff = w.diffs.lookup(now, target)
		dec := assemblepullrequest.Decide(now, facts)
		if needsDiff(dec) {
			if err := w.fetchDiff(ctx, target); err != nil {
				return examined{}, err
			}
			fetched = true
			continue
		}
		if dec.Legacy || dec.Ended {
			return examined{drop: true, fetched: fetched}, nil
		}
		return examined{
			decision: toStoredDecision(now, dec, prev),
			due:      workerDue(now, dec), fetched: fetched,
		}, nil
	}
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

func (w *Worker) persist(
	ctx context.Context, existing, merged map[string]store.ReviewDecision,
) error {
	same, err := sameReviews(existing, merged)
	if err != nil || same {
		return err
	}
	return w.store.KeepReviews(ctx, merged)
}

func activeDecisions(
	existing map[string]store.ReviewDecision, pulls []github.PullRequest,
) (map[string]store.ReviewDecision, map[string]bool) {
	out := make(map[string]store.ReviewDecision, len(pulls))
	open := make(map[string]bool, len(pulls))
	for _, p := range pulls {
		key := p.Key()
		open[key] = true
		if dec, ok := existing[key]; ok {
			out[key] = dec
		}
	}
	return out, open
}

func linkedIdentifier(p github.PullRequest) string {
	ref := assemblepullrequest.ExtractIssueID(p.Title)
	if ref.Kind != assemblepullrequest.IssueFound {
		return ""
	}
	return ref.Identifier
}

func pullRequestKey(repo string, number int) string {
	return strings.ToLower(repo) + "#" + strconv.Itoa(number)
}

func needsDiff(dec assemblepullrequest.Decision) bool {
	return slices.ContainsFunc(dec.Actions, func(a workflow.Action) bool {
		return a.Kind == workflow.ActionNeed
	})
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

func sameReviews(a, b map[string]store.ReviewDecision) (bool, error) {
	if len(a) == 0 && len(b) == 0 {
		return true, nil
	}
	rawA, errA := json.Marshal(a)
	rawB, errB := json.Marshal(b)
	return bytes.Equal(rawA, rawB), errors.Join(errA, errB)
}
