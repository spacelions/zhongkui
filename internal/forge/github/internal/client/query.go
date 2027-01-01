package client

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/translate"
)

// Poll is what a poll of GitHub is made with: what to ask about, and what was
// known before.
type Poll struct {
	// Repositories are those followed, each once, whatever their case.
	Repositories []string
	// Watched has the names, in lower case, of the repositories whose changes
	// count. One that it does not have is polled for the first time.
	Watched map[string]bool
	// ChangedSince is from when to ask for the pull requests that changed, or
	// the zero time.
	ChangedSince time.Time
	// Seen is the mark of each pull request at the last poll, by its ID.
	Seen map[string]string
	// Open are the kept open pull requests of Repositories.
	Open []forge.PullRequest
}

// Query asks GitHub for the pull requests of the repositories that changed,
// for incomplete cached reads and for kept open ones that have no mark,
// returning a vendor-neutral forge.PollSnapshot.
func (c Client) Query(
	ctx context.Context, poll Poll,
) (forge.PollSnapshot, error) {
	seen, first, branches, err := c.marks(ctx, poll)
	if err != nil {
		return forge.PollSnapshot{}, err
	}
	// The marks of a repository that is polled for the first time do not
	// count: every one of its pull requests is asked for in full.
	before := maps.Clone(poll.Seen)
	for id := range first {
		delete(before, id)
	}
	pullRequests, err := c.changed(ctx, seen, before, poll.Open, branches)
	if err != nil {
		return forge.PollSnapshot{}, err
	}
	main := make(map[string]forge.MainBranch, len(branches))
	for repo, summary := range branches {
		built, err := translate.MainBranch(summary)
		if err != nil {
			return forge.PollSnapshot{}, err
		}
		main[repo] = built
	}
	return forge.PollSnapshot{
		PullRequests: pullRequests, Seen: seen, Main: main,
	}, nil
}

// marks asks GitHub, one repository after the other, for a mark of each pull
// request that is open or changed and for the summary of its main branch. For
// a repository polled for the first time, only the open ones and the newest
// few are asked for, and first holds their IDs.
func (c Client) marks(
	ctx context.Context, poll Poll,
) (all, first map[string]string, branches map[string]mainbranch.Summary,
	err error,
) {
	all, first = map[string]string{}, map[string]string{}
	branches = map[string]mainbranch.Summary{}
	for _, repo := range poll.Repositories {
		key := strings.ToLower(repo)
		before := poll.Watched[key]
		since := poll.ChangedSince
		if !before {
			since = time.Time{}
		}
		marks, branch, err := c.pullRequestMarks(ctx, repo, since)
		if err != nil {
			return nil, nil, nil, err
		}
		branches[key] = branch
		maps.Copy(all, marks)
		if !before {
			maps.Copy(first, marks)
		}
	}
	return all, first, branches, nil
}

// changed asks GitHub in full for each pull request whose mark changed, each
// cached open pull request that lacks complete read metadata when its main
// branch is known, and kept open ones that have no mark.
func (c Client) changed(
	ctx context.Context, seen, before map[string]string,
	stored []forge.PullRequest,
	branches map[string]mainbranch.Summary,
) ([]forge.PullRequest, error) {
	ask := map[string]bool{}
	for id := range seen {
		if seen[id] != before[id] {
			ask[id] = true
		}
	}
	var missing []forge.PullRequest
	for _, p := range stored {
		id := p.RemoteID()
		if _, there := seen[id]; !there {
			missing = append(missing, p)
			ask[id] = true
		} else if needsRefresh(p, branches) {
			ask[id] = true
		}
	}
	// With no ID, nothing is asked.
	ids := slices.Sorted(maps.Keys(ask))
	all, err := c.PullRequestsByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	returned := map[string]bool{}
	for _, p := range all {
		returned[p.RemoteID()] = true
	}
	for _, id := range ids {
		if !returned[id] {
			delete(seen, id)
		}
	}
	for _, p := range missing {
		if !returned[p.RemoteID()] {
			all = append(all, p.AsGone())
		}
	}
	return all, nil
}

// needsRefresh reports whether a cached open pull request lacks fields
// required for review decisions when GitHub supplied its main branch's
// current pin.
func needsRefresh(
	p forge.PullRequest, branches map[string]mainbranch.Summary,
) bool {
	if branches[strings.ToLower(p.Repository())].SHA == "" {
		return false
	}
	return p.Origin() == forge.OriginUnknown ||
		p.Head() != "" && len(p.Commits()) == 0
}
