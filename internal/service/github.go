package service

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/store"
)

// goneState is the state that zk gives a pull request that GitHub no longer
// returns. It is not one of GitHub's.
const goneState = "GONE"

// closedAs is why a pull request with a state is not an open one any more. It
// has nothing for one that is open.
var closedAs = map[string]string{
	"MERGED": "merged", "CLOSED": "closed", goneState: "gone from GitHub",
}

// githubSide is GitHub, as a loop asks it.
func (f Flow) githubSide() side {
	return side{
		name: store.GitHub, title: "GitHub", interval: GitHubInterval,
		last: func(s store.State) store.Look { return s.GitHub },
		ask:  f.askGitHub,
	}
}

// askGitHub asks GitHub about the repositories in following. Its error is one
// of the database.
func (f Flow) askGitHub(
	ctx context.Context, s store.Store, following []store.Followed,
	last store.Look,
) (got, error) {
	names := repositories(following)
	stored, err := store.ReadOpenPullRequests[github.PullRequest](ctx, s, names)
	if err != nil {
		return got{}, err
	}
	return f.fromGitHub(ctx, names, last, stored), nil
}

// fromGitHub is what GitHub answers about repositories, or why it gives
// nothing.
func (f Flow) fromGitHub(
	ctx context.Context, repositories []string, last store.Look,
	stored []github.PullRequest,
) got {
	seen, err := f.marks(ctx, repositories, since(last))
	if err != nil {
		return got{failure: err}
	}
	rows, err := f.pullRequests(ctx, seen, last.Seen, stored)
	if err != nil {
		return got{failure: err}
	}
	return got{
		answers: []store.Answer{store.PullRequestAnswer(rows)}, seen: seen,
	}
}

// marks asks GitHub, one repository after the other, for a mark of each pull
// request that is open or changed since from.
func (f Flow) marks(
	ctx context.Context, repositories []string, from time.Time,
) (map[string]string, error) {
	all := map[string]string{}
	for _, repository := range repositories {
		marks, err := f.github.PullRequestMarks(ctx, repository, from)
		if err != nil {
			return nil, err
		}
		maps.Copy(all, marks)
	}
	return all, nil
}

// pullRequests asks GitHub in full for each pull request whose mark in seen is
// not the one in before, and for those of stored, the stored open ones, that
// have no mark: they were probably merged or closed a while ago. It returns
// them as the database takes them. One that GitHub does not return loses its
// mark in seen, so it is asked for again.
func (f Flow) pullRequests(
	ctx context.Context, seen, before map[string]string,
	stored []github.PullRequest,
) ([]store.PullRequest, error) {
	var ids []string
	for _, id := range slices.Sorted(maps.Keys(seen)) {
		if seen[id] != before[id] {
			ids = append(ids, id)
		}
	}
	var missing []github.PullRequest
	for _, p := range stored {
		if _, there := seen[p.ID]; !there {
			missing = append(missing, p)
			ids = append(ids, p.ID)
		}
	}
	// With no ID, nothing is asked.
	all, err := f.github.PullRequestsByID(ctx, ids)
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
			p.State = goneState
			all = append(all, p)
		}
	}
	return toRows(all), nil
}

// toRows returns pull requests as the database takes them.
func toRows(pullRequests []github.PullRequest) []store.PullRequest {
	rows := make([]store.PullRequest, 0, len(pullRequests))
	for _, p := range pullRequests {
		rows = append(rows, store.PullRequest{
			Repository: p.Repository.NameWithOwner, Number: p.Number,
			Closed: closedAs[p.State], Answer: p,
		})
	}
	return rows
}

// repositories returns the repositories in following, each once, whatever
// their case.
func repositories(following []store.Followed) []string {
	names := make([]string, 0, len(following))
	for _, f := range following {
		names = append(names, f.Repository)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Compare(strings.ToLower(a), strings.ToLower(b))
	})
	return slices.CompactFunc(names, strings.EqualFold)
}
