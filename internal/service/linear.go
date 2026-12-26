package service

import (
	"context"
	"slices"
	"time"

	"github.com/spacelions/zhongkui/internal/keychain"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
)

// overlap is how far before the last answer a question about changes starts,
// so that clocks that differ a little lose nothing.
const overlap = time.Hour

// linearSide is Linear, as a loop asks it.
func (f Flow) linearSide() side {
	return side{
		name: store.Linear, title: "Linear", interval: LinearInterval,
		last: func(s store.State) store.Look { return s.Linear },
		ask:  f.askLinear,
	}
}

// since returns from when to ask for changes after the last look, or the zero
// time before the first answer.
func since(last store.Look) time.Time {
	if last.Answered.IsZero() {
		return time.Time{}
	}
	return last.Answered.Add(-overlap)
}

// askLinear asks Linear about the projects in following, with the key that zk
// uses. Its error is one of the database.
func (f Flow) askLinear(
	ctx context.Context, s store.Store, following []store.Followed,
	last store.Look,
) (got, error) {
	ids := projects(following)
	stored, err := store.ReadOpenIssues[linear.Issue](ctx, s, ids)
	if err != nil {
		return got{}, err
	}
	return f.fromLinear(ctx, ids, since(last), stored), nil
}

// fromLinear is what Linear answers about projects, or why it gives nothing.
func (f Flow) fromLinear(
	ctx context.Context, projects []string, from time.Time,
	stored []linear.Issue,
) got {
	// The service has no LINEAR_API_KEY: launchd passes on nothing.
	key, err := keychain.Keychain{}.KeptLinearKey(ctx)
	if err != nil {
		return got{failure: err}
	}
	issues, err := f.issues(ctx, key, projects, from, stored)
	if err != nil {
		return got{failure: err}
	}
	return got{answers: []store.Answer{store.IssueAnswer(toKeep(issues))}}
}

// issues asks Linear for the open issues of projects and those that changed
// since from, and by ID for those of stored, the stored open ones, that are not
// among them.
func (f Flow) issues(
	ctx context.Context, key string, projects []string, from time.Time,
	stored []linear.Issue,
) ([]linear.Issue, error) {
	issues, err := f.linear.OpenIssues(ctx, key, projects, from)
	if err != nil {
		return nil, err
	}
	id := func(i linear.Issue) string { return i.ID }
	left := without(stored, issues, id)
	if len(left) == 0 {
		return issues, nil
	}
	ids := make([]string, 0, len(left))
	for _, i := range left {
		ids = append(ids, i.ID)
	}
	again, err := f.linear.IssuesByID(ctx, key, ids...)
	if err != nil {
		return nil, err
	}
	issues = append(issues, again...)
	// One that Linear no longer returns was deleted.
	for _, gone := range without(left, again, id) {
		gone.ArchivedAt = time.Now().UTC().Format(time.RFC3339)
		issues = append(issues, gone)
	}
	return issues, nil
}

// projects returns the IDs of the projects in following, each once.
func projects(following []store.Followed) []string {
	ids := make([]string, 0, len(following))
	for _, f := range following {
		ids = append(ids, f.Project)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// without returns those of a whose ID, which id gives, none of b has.
func without[T any](a, b []T, id func(T) string) []T {
	there := map[string]bool{}
	for _, i := range b {
		there[id(i)] = true
	}
	var rest []T
	for _, i := range a {
		if !there[id(i)] {
			rest = append(rest, i)
		}
	}
	return rest
}

// closed says why an issue is not an open one any more, or "".
func closed(issue linear.Issue) string {
	switch issue.State.Type {
	case "completed", "canceled", "duplicate":
		return "finished"
	}
	if issue.ArchivedAt != "" {
		return "archived or deleted"
	}
	return ""
}

// toKeep returns issues as the database takes them.
func toKeep(issues []linear.Issue) []store.Issue {
	keep := make([]store.Issue, 0, len(issues))
	for _, i := range issues {
		keep = append(keep, store.Issue{
			ID: i.ID, Identifier: i.Identifier, Project: i.Project.ID,
			Closed: closed(i), Answer: i,
		})
	}
	return keep
}
