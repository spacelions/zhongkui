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

// Review is a submitted review of a pull request.
type Review struct {
	ID          string
	Author      string
	StateText   string
	Body        string
	URL         string
	SubmittedAt time.Time
	Commit      string
	Ours        bool
	CommentOnly bool
	Comments    []Comment
}

// Validate checks r's nested comments.
func (r Review) Validate() error {
	for _, c := range r.Comments {
		if err := c.Validate(); err != nil {
			return err
		}
	}
	return nil
}
