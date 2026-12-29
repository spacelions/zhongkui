package door

import "example.com/repo/internal/store"

// PullRequestsQuery is the piece that query_pullrequests.go may declare,
// though the file's stem spells it in lower case.
type PullRequestsQuery struct{}

// NewPullRequestsQuery is a constructor that takes a type of the store other
// than the store.
func NewPullRequestsQuery(store.Poll) PullRequestsQuery {
	return PullRequestsQuery{}
}
