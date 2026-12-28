// diff.go caches verified git diffs between main and pull request commits
// for internal/runner/pullrequest and tracks per-pull-request retry backoffs
// when git fetches fail, so one failing repository or commit does not block
// unrelated pull requests.

package pullrequest

import (
	"context"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/assemble"
	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/git"
)

// diffRetryDelay is how long the worker waits before retrying a failed git
// diff fetch for the same pull request and commit pair.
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
