package dashboard

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/store"
)

// PullRequest is a pull request as GitHub answered it.
type PullRequest = github.PullRequest

// goneState is the state that zk gives a pull request that GitHub no longer
// returns. It is not one of GitHub's.
const goneState = "GONE"

// closedAs is why a pull request with a state is not an open one any more. It
// has nothing for one that is open.
var closedAs = map[string]string{
	"MERGED": "merged", "CLOSED": "closed", goneState: "gone from GitHub",
}

// repositories returns the repositories in following, each once, whatever
// their case.
func repositories(following []Followed) []string {
	names := make([]string, 0, len(following))
	for _, f := range following {
		names = append(names, f.Repository)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Compare(strings.ToLower(a), strings.ToLower(b))
	})
	return slices.CompactFunc(names, strings.EqualFold)
}

// lookGitHub asks GitHub for the open pull requests of repositories, one
// repository after the other, and by ID for those of stored, the stored open
// ones, that are not among them: they were probably merged or closed. It
// returns the pull requests in both answers, as the database takes them.
func (f Flow) lookGitHub(
	ctx context.Context, repositories []string, stored []PullRequest,
) answer[store.PullRequest] {
	at := time.Now()
	var pullRequests []PullRequest
	for _, repository := range repositories {
		open, err := f.github.OpenPullRequests(ctx, repository)
		if err != nil {
			return answer[store.PullRequest]{failure: err}
		}
		pullRequests = append(pullRequests, open...)
	}
	id := func(p PullRequest) string { return p.ID }
	if left := without(stored, pullRequests, id); len(left) > 0 {
		ids := make([]string, 0, len(left))
		for _, p := range left {
			ids = append(ids, p.ID)
		}
		// A pull request that slipped between two pages comes back open.
		again, err := f.github.PullRequestsByID(ctx, ids)
		if err != nil {
			return answer[store.PullRequest]{failure: err}
		}
		pullRequests = append(pullRequests, again...)
		for _, p := range without(left, again, id) {
			p.State = goneState
			pullRequests = append(pullRequests, p)
		}
	}
	rows := make([]store.PullRequest, 0, len(pullRequests))
	for _, p := range pullRequests {
		rows = append(rows, store.PullRequest{
			Repository: p.Repository.NameWithOwner, Number: p.Number,
			Closed: closedAs[p.State], Answer: p,
		})
	}
	return answer[store.PullRequest]{rows: rows, at: at}
}
