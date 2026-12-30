package client

import (
	"context"
	"time"

	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/response"
)

// Poll is what a poll of Linear is made with: what to ask about, and what was
// known before.
type Poll struct {
	// Projects are the IDs of the projects followed, each once.
	Projects []string
	// ChangedSince is from when to ask for the issues that changed, or the zero
	// time.
	ChangedSince time.Time
	// Open are the kept open issues of Projects.
	Open []response.LinearIssue
}

// Result is what a poll of Linear brings.
type Result struct {
	// Issues are those to keep.
	Issues []response.LinearIssue
}

// Query asks Linear for the open issues of the projects and those that changed,
// and for what became of the kept open ones that are not among them.
func (c Client) Query(
	ctx context.Context, key string, poll Poll,
) (Result, error) {
	issues, err := c.current(ctx, key, poll)
	if err != nil {
		return Result{}, err
	}
	return Result{Issues: issues}, nil
}

// current returns the issues that poll asks for, and by ID those of its kept
// open ones that are not among them.
func (c Client) current(
	ctx context.Context, key string, poll Poll,
) ([]response.LinearIssue, error) {
	issues, err := c.OpenIssues(ctx, key, poll.Projects, poll.ChangedSince)
	if err != nil {
		return nil, err
	}
	left := without(poll.Open, issues)
	if len(left) == 0 {
		return issues, nil
	}
	ids := make([]string, 0, len(left))
	for _, i := range left {
		ids = append(ids, i.ID)
	}
	again, err := c.IssuesByID(ctx, key, ids...)
	if err != nil {
		return nil, err
	}
	issues = append(issues, again...)
	// One that Linear no longer returns was deleted.
	for _, gone := range without(left, again) {
		gone.ArchivedAt = time.Now().UTC().Format(time.RFC3339)
		issues = append(issues, gone)
	}
	return issues, nil
}

// without returns those of a whose ID none of b has.
func without(a, b []response.LinearIssue) []response.LinearIssue {
	there := map[string]bool{}
	for _, i := range b {
		there[i.ID] = true
	}
	var rest []response.LinearIssue
	for _, i := range a {
		if !there[i.ID] {
			rest = append(rest, i)
		}
	}
	return rest
}
