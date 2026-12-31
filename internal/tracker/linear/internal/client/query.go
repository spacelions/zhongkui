package client

import (
	"context"
	"slices"
	"time"

	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/response"
)

// Poll is what a poll of Linear is made with: what to ask about, and which
// open issue IDs were known before.
type Poll struct {
	// Projects are the IDs of the projects followed, each once.
	Projects []string
	// ChangedSince is from when to ask for the issues that changed, or the zero
	// time.
	ChangedSince time.Time
	// OpenIDs are the IDs of the kept open issues of Projects.
	OpenIDs []string
}

// Result is what a poll of Linear brings.
type Result struct {
	// Issues are the issues returned by Linear.
	Issues []response.LinearIssue
	// DeletedIDs are IDs from OpenIDs that Linear no longer returns.
	DeletedIDs []string
}

// Query asks Linear for the open issues of the projects and those that changed,
// and for what became of the kept open IDs that are not among them.
func (c Client) Query(
	ctx context.Context, key string, poll Poll,
) (Result, error) {
	issues, err := c.OpenIssues(ctx, key, poll.Projects, poll.ChangedSince)
	if err != nil {
		return Result{}, err
	}
	left := missingIDs(poll.OpenIDs, issues)
	if len(left) == 0 {
		return Result{Issues: issues}, nil
	}
	again, err := c.IssuesByID(ctx, key, left...)
	if err != nil {
		return Result{}, err
	}
	issues = append(issues, again...)
	return Result{Issues: issues, DeletedIDs: missingIDs(left, again)}, nil
}

// missingIDs returns those IDs in want that none of have contains.
func missingIDs(want []string, have []response.LinearIssue) []string {
	var rest []string
	for _, id := range want {
		if !slices.ContainsFunc(have, func(i response.LinearIssue) bool {
			return i.ID == id
		}) {
			rest = append(rest, id)
		}
	}
	return rest
}
