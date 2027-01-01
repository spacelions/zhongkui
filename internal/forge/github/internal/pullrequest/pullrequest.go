// Package pullrequest holds zk's readings of a pull request as GitHub returns
// it: its key, which of its lists GitHub cut short, why it is closed, whose
// review it is, and how each check that the main branch requires stands on
// its latest commit.
package pullrequest

import (
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
)

// Gone is the state that zk gives a pull request that GitHub no longer
// returns. It is not one of GitHub's.
const Gone = "GONE"

// closedAs is why a pull request with a state is not an open one any more. It
// has nothing for one that is open.
var closedAs = map[string]string{
	"MERGED": "merged", "CLOSED": "closed", Gone: "gone from GitHub",
}

// Key returns the name that zk knows p by, owner/name#number in lower case:
// GitHub does not tell capitals apart in these names.
func Key(p response.GitHubPullRequest) string {
	return forge.PullRequestKey(p.Repository.NameWithOwner, p.Number)
}

// Closed says why p is not an open one any more, or "".
func Closed(p response.GitHubPullRequest) string {
	return closedAs[p.State]
}

// Latest returns the latest commit of p, or nil.
func Latest(p response.GitHubPullRequest) *response.GitHubCommit {
	if len(p.Commits.Nodes) == 0 {
		return nil
	}
	return &p.Commits.Nodes[0].Commit
}

// TruncatedLists returns the names of required lists on p that GitHub
// truncated, in a stable order.
func TruncatedLists(p response.GitHubPullRequest) []string {
	var cut []string
	if head := Latest(p); head != nil && head.StatusCheckRollup != nil &&
		truncated(head.StatusCheckRollup.Contexts) {
		cut = append(cut, "checks")
	}
	if truncated(p.Reviews) {
		cut = append(cut, "reviews")
	}
	for _, r := range p.Reviews.Nodes {
		if truncated(r.Comments) {
			cut = append(cut, "review comments")
			break
		}
	}
	if truncated(p.Comments) {
		cut = append(cut, "comments")
	}
	return cut
}

// truncated reports whether GitHub had more entries than l holds.
func truncated[T any](l response.GitHubList[T]) bool {
	return l.PageInfo.HasNextPage || l.PageInfo.HasPreviousPage ||
		l.TotalCount > len(l.Nodes)
}
