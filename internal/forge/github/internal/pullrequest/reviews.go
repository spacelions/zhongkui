package pullrequest

import (
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
)

// SubmittedStates are the states of a review that has been submitted; zk
// asks GitHub for reviews in these states only.
var SubmittedStates = []string{
	"APPROVED", "CHANGES_REQUESTED", "COMMENTED", "DISMISSED",
}

// Ours says whether zk's GitHub account submitted r: it wrote r, and r is in
// one of the states of a submitted review, not a draft.
func Ours(r response.GitHubReview) bool {
	return r.ViewerDidAuthor &&
		slices.Contains(SubmittedStates, strings.ToUpper(r.State))
}
