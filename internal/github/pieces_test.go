package github

import (
	"errors"
	"testing"

	"github.com/spacelions/zhongkui/internal/store"
)

// TestZeroQuery checks that a PullRequestsQuery that NewPullRequestsQuery did
// not make reads nothing.
func TestZeroQuery(t *testing.T) {
	var q PullRequestsQuery
	_, openErr := q.Open(t.Context(), nil, []string{"o/r"})
	_, _, oneErr := q.One(t.Context(), nil, "o/r", 1)
	_, _, mainErr := q.Main(store.Look{}, "o/r")
	for _, err := range []error{openErr, oneErr, mainErr} {
		if !errors.Is(err, errZeroQuery) {
			t.Error(err)
		}
	}
}

// TestReviewChecksFirst checks that a review for a repository that is not
// owner/name is refused before any token is fetched.
func TestReviewChecksFirst(t *testing.T) {
	posted, err := NewReviewCommand("http://127.0.0.1:9").Run(
		t.Context(), "not a repository", 1, "abc", "body",
	)
	if !errors.Is(err, ErrRepository) || posted != (Posted{}) {
		t.Error(posted, err)
	}
}
