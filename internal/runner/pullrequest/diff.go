// diff.go caches verified git diffs between main and pull request commits
// for internal/runner/pullrequest, fetches pinned repository snapshots for run
// preparation, and tracks per-pull-request retry backoffs when git fetches or
// run preparations fail.

package pullrequest

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/assemble"
	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/runner"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/workflow"
)

// diffRetryDelay is how long the worker waits before retrying a failed git
// diff fetch or run preparation for the same pull request and commit pair.
const diffRetryDelay = 5 * time.Minute

type (
	diffTarget  struct{ pullRequestKey, repo, mainSHA, headSHA string }
	diffKey     struct{ repo, mainSHA, headSHA string }
	baseKey     struct{ repo, mergeBase, headSHA string }
	diffValue   struct{ changedFiles, addedLines []string }
	diffFailure struct {
		mainSHA, headSHA, reason string
		due                      time.Time
	}
	prepKey     struct{ repo, mainSHA, headSHA, role string }
	prepFailure struct {
		reason string
		due    time.Time
	}
)

// diffCache caches git diffs by (repo, mainSHA, headSHA) ->
// (repo, mergeBase, headSHA) and isolates fetch failure backoff per pull
// request.
type diffCache struct {
	root     string
	byInput  map[diffKey]baseKey
	byBase   map[baseKey]diffValue
	failures map[string]diffFailure
}

func newDiffCache(root string) *diffCache {
	return &diffCache{
		root: root, byInput: map[diffKey]baseKey{},
		byBase: map[baseKey]diffValue{}, failures: map[string]diffFailure{},
	}
}

func (c *diffCache) lookup(
	now time.Time, t diffTarget,
) assemblepullrequest.DiffFact {
	if t.mainSHA == "" || t.headSHA == "" {
		return assemblepullrequest.DiffFact{Presence: assemble.Absent}
	}
	key := diffKey{strings.ToLower(t.repo), t.mainSHA, t.headSHA}
	if base, ok := c.byInput[key]; ok {
		val := c.byBase[base]
		return assemblepullrequest.DiffFact{
			Presence: assemble.Known, MainSHA: t.mainSHA, HeadSHA: t.headSHA,
			ChangedFiles: val.changedFiles, AddedLines: val.addedLines,
		}
	}
	if f, ok := c.failures[t.pullRequestKey]; ok && f.mainSHA == t.mainSHA &&
		f.headSHA == t.headSHA && now.Before(f.due) {
		return assemblepullrequest.DiffFact{
			Presence: assemble.Unavailable, MainSHA: t.mainSHA,
			HeadSHA: t.headSHA, Reason: f.reason, Due: f.due,
		}
	}
	return assemblepullrequest.DiffFact{Presence: assemble.Absent}
}

func (c *diffCache) acquire(ctx context.Context, t diffTarget) error {
	copyRepo, err := git.OpenCopy(ctx, c.root, t.repo)
	if err == nil {
		_, err = copyRepo.Fetch(ctx, t.mainSHA, t.headSHA)
	}
	var comparison git.Comparison
	if err == nil {
		comparison, err = copyRepo.Compare(ctx, t.mainSHA, t.headSHA)
	}
	if err != nil {
		if ctx.Err() == nil {
			c.failures[t.pullRequestKey] = diffFailure{
				mainSHA: t.mainSHA, headSHA: t.headSHA, reason: err.Error(),
				due: time.Now().UTC().Round(0).Add(diffRetryDelay),
			}
		}
		return err
	}
	delete(c.failures, t.pullRequestKey)
	repoKey := strings.ToLower(t.repo)
	base := baseKey{repoKey, comparison.MergeBase, t.headSHA}
	c.byInput[diffKey{repoKey, t.mainSHA, t.headSHA}] = base
	c.byBase[base] = diffValue{comparison.ChangedFiles, comparison.AddedLines}
	return nil
}

func verifySnapMain(
	snap store.PullRequestSnapshot[linear.Issue, github.PullRequest],
	repo string,
) (github.RepositoryMain, config.Config, error) {
	if !snap.Found {
		return github.RepositoryMain{}, config.Config{},
			errors.New("pull request no longer exists")
	}
	mainMeta, ok, err := decodeMain(snap.State.GitHub.Main, repo)
	if err != nil {
		return github.RepositoryMain{}, config.Config{}, err
	}
	if !ok || mainMeta.SHA == "" ||
		mainMeta.SettingsStatus != github.SettingsPresent ||
		mainMeta.SettingsBlobID == "" {
		return github.RepositoryMain{}, config.Config{},
			errors.New("pinned main metadata or settings blob is missing")
	}
	cfg, err := config.Parse([]byte(mainMeta.SettingsText), mainMeta.SHA)
	return mainMeta, cfg, err
}

func fetchPinnedRepo(
	ctx context.Context, reposRoot, repo string,
	mainMeta github.RepositoryMain, headSHA string,
) (git.Copy, git.Branch, git.Comparison, []byte, error) {
	cp, err := git.OpenCopy(ctx, reposRoot, repo)
	if err != nil {
		return git.Copy{}, git.Branch{}, git.Comparison{}, nil, err
	}
	pinnedMain, err := cp.Fetch(ctx, mainMeta.SHA, headSHA)
	if err != nil {
		return git.Copy{}, git.Branch{}, git.Comparison{}, nil, err
	}
	blobID, found, err := cp.Repo().BlobID(ctx, pinnedMain, config.Path)
	if err != nil || !found || blobID != mainMeta.SettingsBlobID {
		return git.Copy{}, git.Branch{}, git.Comparison{}, nil, cmp.Or(
			err, errors.New("settings blob on main does not match pinned commit"),
		)
	}
	comp, err := cp.Compare(ctx, mainMeta.SHA, headSHA)
	var patch []byte
	if err == nil {
		patch, err = cp.DiffPatch(ctx, mainMeta.SHA, headSHA)
	}
	return cp, pinnedMain, comp, patch, err
}

func applyPrepBackoff(
	now time.Time, facts assemblepullrequest.Facts,
	dec assemblepullrequest.Decision, fails map[prepKey]prepFailure,
) assemblepullrequest.Decision {
	if !dec.HasInput || facts.MainSHA == "" || len(fails) == 0 {
		return dec
	}
	actions := slices.Clone(dec.Actions)
	for i, a := range actions {
		if a.Kind != workflow.ActionStart {
			continue
		}
		pk := prepKey{
			strings.ToLower(facts.Repository), facts.MainSHA,
			facts.HeadSHA, a.Step,
		}
		fail, ok := fails[pk]
		if !ok {
			continue
		}
		if !now.Before(fail.due) {
			delete(fails, pk)
			continue
		}
		actions[i] = workflow.Action{
			Kind: workflow.ActionWait, Step: a.Step,
			Reason: fail.reason, Due: fail.due,
		}
	}
	dec.Actions = actions
	return dec
}

func (w *Worker) acquireForCandidate(
	ctx context.Context, alloc Allocation, liveDue time.Time,
) (bool, error) {
	snap, err := store.ReadPullRequestSnapshot[
		linear.Issue, github.PullRequest,
	](ctx, w.store, alloc.Repository, alloc.Number, linkedIdentifier)
	if err != nil || !snap.Found {
		return false, err
	}
	mainMeta, ok, err := decodeMain(snap.State.GitHub.Main, alloc.Repository)
	if err != nil || !ok || mainMeta.SHA == "" ||
		snap.PullRequest.HeadRefOID == "" {
		return false, err
	}
	opCtx, cancel := boundByDeadline(ctx, liveDue)
	defer cancel()
	fErr := w.diffs.acquire(opCtx, diffTarget{
		alloc.Key, alloc.Repository, mainMeta.SHA, snap.PullRequest.HeadRefOID,
	})
	if opCtx.Err() != nil && ctx.Err() == nil {
		return true, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if fErr != nil {
		w.log.Warn("git diff fetch failed",
			"pull_request", alloc.Key, "error", fErr)
	}
	return false, nil
}

func (w *Worker) recordPrepFailure(
	ctx context.Context, alloc Allocation, mainSHA string, prepErr error,
) {
	if mainSHA == "" {
		if st, err := store.ReadState(ctx, w.store); err == nil {
			if m, ok, dErr := decodeMain(
				st.GitHub.Main, alloc.Repository,
			); dErr == nil && ok {
				mainSHA = m.SHA
			}
		}
	}
	pk := prepKey{
		strings.ToLower(alloc.Repository), mainSHA,
		alloc.Input.Head, alloc.Role,
	}
	w.prepFails[pk] = prepFailure{
		reason: prepErr.Error(),
		due:    time.Now().UTC().Round(0).Add(diffRetryDelay),
	}
	w.log.Warn("review preparation failed", "pull_request", alloc.Key,
		"role", alloc.Role, "error", prepErr)
}

func boundByDeadline(
	ctx context.Context, deadline time.Time,
) (context.Context, context.CancelFunc) {
	if deadline.IsZero() {
		return ctx, func() {}
	}
	return context.WithDeadline(ctx, deadline)
}

func (w *Worker) discardRunCache(
	ctx context.Context, repo string, paths runner.Paths,
) {
	if err := w.cleanupRun(
		context.WithoutCancel(ctx), repo, paths.CheckoutDir, paths.RunDir,
	); err != nil {
		w.log.Warn("cleanup of unstarted run failed", "path", paths.RunDir,
			"error", err)
	}
}

func (w *Worker) cleanupRun(
	ctx context.Context, repo, worktreePath, runDir string,
) error {
	if repo != "" && worktreePath != "" &&
		runner.IsRunOwnedPath(w.home, worktreePath) {
		cp, err := git.OpenCopy(ctx, w.diffs.root, repo)
		if err != nil {
			return err
		}
		if err := cp.RemoveWorktree(ctx, worktreePath); err != nil {
			return err
		}
	}
	return runner.CleanRunDir(w.home, runDir)
}

func recheckAt() time.Time {
	return time.Now().UTC().Round(0).Add(survivorRecheck)
}

func linkedIdentifier(p github.PullRequest) string {
	ref := assemblepullrequest.ExtractIssueID(p.Title)
	if ref.Kind != assemblepullrequest.IssueFound {
		return ""
	}
	return ref.Identifier
}
