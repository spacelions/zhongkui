package pullrequest

import (
	"testing"

	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
)

// TestOurs checks that a review is ours only when zk's account wrote it and
// submitted it, in any of GitHub's submitted states, whatever their case.
func TestOurs(t *testing.T) {
	for _, c := range []struct {
		state  string
		viewer bool
		want   bool
	}{
		{"APPROVED", true, true},
		{"CHANGES_REQUESTED", true, true},
		{"COMMENTED", true, true},
		{"DISMISSED", true, true},
		{"commented", true, true},
		{"COMMENTED", false, false},
		{"PENDING", true, false},
		{"", true, false},
		{"SOMETHING_NEW", true, false},
	} {
		r := response.GitHubReview{State: c.state, ViewerDidAuthor: c.viewer}
		if got := Ours(r); got != c.want {
			t.Errorf("%q written by zk's account %v: %v", c.state, c.viewer, got)
		}
	}
}
