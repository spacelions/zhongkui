package dashboard

import (
	"cmp"
	"context"
	"time"

	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
)

// refresh asks Linear and GitHub about what stored follows, at the same time,
// and keeps what each answers. When one gives no answer, nothing of it is
// written and its failure says why.
func (f Flow) refresh(
	ctx context.Context, s store.Store, stored store.View[linear.Issue],
	pullRequests []PullRequest,
) (linearFailure, githubFailure, err error) {
	var issues answer[store.Issue]
	var answered answer[store.PullRequest]
	atOnce(func() {
		issues = f.lookLinear(ctx, projects(stored.Following), stored.Issues)
	}, func() {
		answered = f.lookGitHub(ctx, repositories(stored.Following), pullRequests)
	})
	// Ctrl-C is an error, not a failure of a service.
	if ctx.Err() != nil {
		return nil, nil, cmp.Or(issues.failure, answered.failure, ctx.Err())
	}
	if issues.failure == nil {
		err = s.Keep(ctx, issues.rows, issues.at)
	}
	if err == nil && answered.failure == nil {
		err = s.KeepPullRequests(ctx, answered.rows, answered.at)
	}
	return issues.failure, answered.failure, err
}

// lookLinear asks Linear about the open issues of projects, of which stored
// are the stored open ones, with the key that zk uses.
func (f Flow) lookLinear(
	ctx context.Context, projects []string, stored []linear.Issue,
) answer[store.Issue] {
	key, err := f.keychain.LinearKey(ctx, f.envKey)
	if err != nil {
		return answer[store.Issue]{failure: err}
	}
	return toWrite(f.ask(ctx, key, projects, stored))
}

// toWrite is what ask returned as an answer of Linear.
func toWrite(
	issues []linear.Issue, at time.Time, failure error,
) answer[store.Issue] {
	return answer[store.Issue]{rows: toKeep(issues), at: at, failure: failure}
}

// ask asks Linear for the open issues of projects, and by ID for those of
// stored, the stored open ones, that are not among them. It returns the issues
// in the answers, and when it asked.
func (f Flow) ask(
	ctx context.Context, key string, projects []string, stored []linear.Issue,
) ([]linear.Issue, time.Time, error) {
	at := time.Now()
	issues, err := f.linear.OpenIssues(ctx, key, projects)
	if err != nil {
		return nil, at, err
	}
	id := func(i linear.Issue) string { return i.ID }
	if left := without(stored, issues, id); len(left) > 0 {
		ids := make([]string, 0, len(left))
		for _, i := range left {
			ids = append(ids, i.ID)
		}
		again, err := f.linear.IssuesByID(ctx, key, ids...)
		if err != nil {
			return nil, at, err
		}
		issues = append(issues, again...)
		for _, gone := range without(left, again, id) {
			gone.ArchivedAt = at.UTC().Format(time.RFC3339)
			issues = append(issues, gone)
		}
	}
	return issues, at, nil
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
