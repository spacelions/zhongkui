package pullrequest

import (
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/github/internal/client"
)

// Ours says whether zk's GitHub account submitted r: it wrote r, and r is in
// one of the states of a submitted review, not a draft.
func Ours(r client.Review) bool {
	return r.ViewerDidAuthor &&
		slices.Contains(client.SubmittedStates, strings.ToUpper(r.State))
}
