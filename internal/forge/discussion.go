package forge

import "time"

// Closure records who closed or merged a pull request, when, and its link.
type Closure struct {
	Who string
	At  time.Time
	URL string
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
	Comments    []Comment
}
