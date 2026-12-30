package client

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/forge/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/pullrequest"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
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
	Open []response.GitHubPullRequest
}

// Result is what a poll of GitHub brings.
type Result struct {
	// PullRequests are those to keep.
	PullRequests []response.GitHubPullRequest
	// Seen is the mark of each pull request now, for the next poll.
	Seen map[string]string
	// Main holds the summary of each repository's main branch from this poll,
	// by the repository name in lower case.
	Main map[string]mainbranch.Summary
}

// Query asks GitHub for the pull requests of the repositories that changed,
// for incomplete cached reads and for kept open ones that have no mark.
func (c Client) Query(ctx context.Context, poll Poll) (Result, error) {
	seen, first, branches, err := c.marks(ctx, poll)
	if err != nil {
		return Result{}, err
	}
	// The marks of a repository that is polled for the first time do not
	// count: every one of its pull requests is asked for in full.
	before := maps.Clone(poll.Seen)
	for id := range first {
		delete(before, id)
	}
	pullRequests, err := c.changed(ctx, seen, before, poll.Open, branches)
	if err != nil {
		return Result{}, err
	}
	return Result{PullRequests: pullRequests, Seen: seen, Main: branches}, nil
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
	stored []response.GitHubPullRequest,
	branches map[string]mainbranch.Summary,
) ([]response.GitHubPullRequest, error) {
	ask := map[string]bool{}
	for id := range seen {
		if seen[id] != before[id] {
			ask[id] = true
		}
	}
	var missing []response.GitHubPullRequest
	for _, p := range stored {
		if _, there := seen[p.ID]; !there {
			missing = append(missing, p)
			ask[p.ID] = true
		} else if needsRefresh(p, branches) {
			ask[p.ID] = true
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
		returned[p.ID] = true
	}
	for _, id := range ids {
		if !returned[id] {
			delete(seen, id)
		}
	}
	for _, p := range missing {
		if !returned[p.ID] {
			p.State = pullrequest.Gone
			all = append(all, p)
		}
	}
	return all, nil
}

// needsRefresh reports whether a cached open pull request lacks fields
// required for review decisions when GitHub supplied its main branch's
// current pin.
func needsRefresh(
	p response.GitHubPullRequest, branches map[string]mainbranch.Summary,
) bool {
	if branches[strings.ToLower(p.Repository.NameWithOwner)].SHA == "" {
		return false
	}
	return p.IsCrossRepository == nil ||
		p.HeadRefOID != "" && len(p.Commits.Nodes) == 0
}
