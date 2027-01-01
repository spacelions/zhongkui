package forge

import (
	"fmt"
	"time"
)

// Closure records who closed or merged a pull request, when, and its link.
type Closure struct {
	Who string
	At  time.Time
	URL string
}

// IsZero reports whether c is the zero value.
func (c Closure) IsZero() bool {
	return c.Who == "" && c.At.IsZero() && c.URL == ""
}

// Comment is a comment on a pull request, or an inline one on a review.
type Comment struct {
	ID        string
	Author    string
	Body      string
	Path      string
	Line      *int
	URL       string
	CreatedAt time.Time
}

// Validate checks c's invariants.
func (c Comment) Validate() error {
	if c.Line != nil && *c.Line < 1 {
		return fmt.Errorf(
			"%w: comment line %d must be positive", ErrPullRequest, *c.Line,
		)
	}
	return nil
}

// ReviewState is the vendor-neutral state of a submitted review.
type ReviewState string

// The states of a submitted review.
const (
	ReviewApproved         ReviewState = "approved"
	ReviewChangesRequested ReviewState = "changes requested"
	ReviewCommented        ReviewState = "commented"
	ReviewDismissed        ReviewState = "dismissed"
	ReviewUnknown          ReviewState = "unknown"
)

// Review is a submitted review of a pull request.
type Review struct {
	ID          string
	Author      string
	State       ReviewState
	Body        string
	URL         string
	SubmittedAt time.Time
	Commit      string
	Ours        bool
	Comments    []Comment
}

// Validate checks r's state and nested comments. Empty State stays valid for
// zero values.
func (r Review) Validate() error {
	switch r.State {
	case "", ReviewApproved, ReviewChangesRequested, ReviewCommented,
		ReviewDismissed, ReviewUnknown:
	default:
		return fmt.Errorf("%w: unknown review state %q", ErrPullRequest, r.State)
	}
	for _, c := range r.Comments {
		if err := c.Validate(); err != nil {
			return err
		}
	}
	return nil
}
