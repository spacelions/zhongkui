package forge

import (
	"fmt"
	"time"
)

// Closure records who closed or merged a pull request, when, and its link.
type Closure struct {
	who string
	at  time.Time
	url string
}

// NewClosure returns a Closure holding who, at, and url.
func NewClosure(who string, at time.Time, url string) Closure {
	return Closure{who: who, at: at, url: url}
}

// Who returns the actor that closed or merged the pull request.
func (c Closure) Who() string { return c.who }

// At returns when the pull request was closed or merged.
func (c Closure) At() time.Time { return c.at }

// URL returns the link to the closing event.
func (c Closure) URL() string { return c.url }

// IsZero reports whether c is empty.
func (c Closure) IsZero() bool {
	return c.who == "" && c.at.IsZero() && c.url == ""
}

// CommentInput holds the fields used to construct a validated Comment.
type CommentInput struct {
	ID        string
	Author    string
	Body      string
	Path      string
	Line      *int
	URL       string
	CreatedAt time.Time
}

// Comment is an immutable comment on a pull request, or an inline review
// comment.
type Comment struct {
	data CommentInput
}

// NewComment validates in and returns a Comment with Line cloned.
func NewComment(in CommentInput) (Comment, error) {
	if in.Line != nil && *in.Line < 1 {
		return Comment{}, fmt.Errorf(
			"%w: comment line %d must be positive", ErrPullRequest, *in.Line,
		)
	}
	in.Line = cloneInt(in.Line)
	return Comment{data: in}, nil
}

func cloneInt(v *int) *int {
	if v == nil {
		return nil
	}
	copyValue := *v
	return &copyValue
}

func cloneClosure(c *Closure) *Closure {
	if c == nil {
		return nil
	}
	copyValue := *c
	return &copyValue
}

func cloneComments(in []Comment) []Comment {
	if in == nil {
		return nil
	}
	out := make([]Comment, len(in))
	for i, c := range in {
		d := c.data
		d.Line = cloneInt(d.Line)
		out[i] = Comment{data: d}
	}
	return out
}

func cloneReviews(in []Review) []Review {
	if in == nil {
		return nil
	}
	out := make([]Review, len(in))
	for i, r := range in {
		d := r.data
		d.Comments = cloneComments(d.Comments)
		out[i] = Review{data: d}
	}
	return out
}

// ID returns the comment's ID.
func (c Comment) ID() string { return c.data.ID }

// Author returns the comment author's login.
func (c Comment) Author() string { return c.data.Author }

// Body returns the comment body.
func (c Comment) Body() string { return c.data.Body }

// Path returns the commented file path, or "".
func (c Comment) Path() string { return c.data.Path }

// Line returns a fresh copy of the commented line number, or nil.
func (c Comment) Line() *int { return cloneInt(c.data.Line) }

// URL returns the comment link.
func (c Comment) URL() string { return c.data.URL }

// CreatedAt returns when the comment was created.
func (c Comment) CreatedAt() time.Time { return c.data.CreatedAt }

// IsZero reports whether c is the zero value.
func (c Comment) IsZero() bool {
	return c.data.ID == "" && c.data.Author == "" && c.data.Body == "" &&
		c.data.Path == "" && c.data.Line == nil && c.data.URL == "" &&
		c.data.CreatedAt.IsZero()
}

// ReviewInput holds the fields used to construct a validated Review.
type ReviewInput struct {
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

// Review is an immutable submitted review of a pull request.
type Review struct {
	data ReviewInput
}

// NewReview returns a Review with Comments cloned.
func NewReview(in ReviewInput) (Review, error) {
	in.Comments = cloneComments(in.Comments)
	return Review{data: in}, nil
}

// ID returns the review's ID.
func (r Review) ID() string { return r.data.ID }

// Author returns the review author's login.
func (r Review) Author() string { return r.data.Author }

// StateText returns the remote service's review state word.
func (r Review) StateText() string { return r.data.StateText }

// Body returns the review body.
func (r Review) Body() string { return r.data.Body }

// URL returns the review link.
func (r Review) URL() string { return r.data.URL }

// SubmittedAt returns when the review was submitted.
func (r Review) SubmittedAt() time.Time { return r.data.SubmittedAt }

// Commit returns the reviewed commit SHA.
func (r Review) Commit() string { return r.data.Commit }

// Ours reports whether zk's account submitted the review.
func (r Review) Ours() bool { return r.data.Ours }

// CommentOnly reports whether the review only comments without approval or
// change request.
func (r Review) CommentOnly() bool { return r.data.CommentOnly }

// Comments returns a copy of the review's inline comments.
func (r Review) Comments() []Comment { return cloneComments(r.data.Comments) }

// IsZero reports whether r is the zero value.
func (r Review) IsZero() bool {
	return r.data.ID == "" && r.data.Author == "" && r.data.StateText == "" &&
		r.data.Body == "" && r.data.URL == "" && r.data.SubmittedAt.IsZero() &&
		r.data.Commit == "" && !r.data.Ours && !r.data.CommentOnly &&
		len(r.data.Comments) == 0
}
