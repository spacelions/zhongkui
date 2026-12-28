package github

import (
	"errors"
	"testing"
)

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
