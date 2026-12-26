package linear

import (
	"context"
	"time"
)

// Look is what a look at Linear is made with: what to ask about, and what was
// known before.
type Look struct {
	// Projects are the IDs of the projects followed, each once.
	Projects []string
	// From has, by its ID, the time from which a change in each project counts.
	// A project that it does not have is looked at for the first time, and
	// gives no change.
	From map[string]time.Time
	// ChangedSince is from when to ask for the issues that changed, or the zero
	// time.
	ChangedSince time.Time
	// Open are the stored open issues of Projects.
	Open []Issue
	// Stored returns the stored issues with these IDs, open or not.
	Stored func(ids []string) ([]Issue, error)
}

// Answer is what a look at Linear brings.
type Answer struct {
	// Issues are those to keep, and Changes what changed in them.
	Issues  []Issue
	Changes []Change
}

// Query asks Linear for the open issues of the projects and those that changed,
// and for what became of the stored open ones that are not among them, and
// compares them with what is stored. It asks Linear who made the changes, when
// there is one to ask about. An error of Stored is returned as it is.
func (c Client) Query(
	ctx context.Context, key string, look Look,
) (Answer, error) {
	issues, err := c.current(ctx, key, look)
	if err != nil {
		return Answer{}, err
	}
	came := make([]string, 0, len(issues))
	for _, i := range issues {
		came = append(came, i.ID)
	}
	stored, err := look.Stored(came)
	if err != nil {
		return Answer{}, err
	}
	var history map[string][]Entry
	if ask := historyNeeded(stored, issues, look.From); len(ask) > 0 {
		history, err = c.Histories(ctx, key, ask)
		if err != nil {
			return Answer{}, err
		}
	}
	return Answer{
		Issues:  issues,
		Changes: changesOf(stored, issues, history, look.From),
	}, nil
}

// current returns the issues that look asks for, and by ID those of its stored
// open ones that are not among them.
func (c Client) current(
	ctx context.Context, key string, look Look,
) ([]Issue, error) {
	issues, err := c.OpenIssues(ctx, key, look.Projects, look.ChangedSince)
	if err != nil {
		return nil, err
	}
	left := without(look.Open, issues)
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
func without(a, b []Issue) []Issue {
	there := map[string]bool{}
	for _, i := range b {
		there[i.ID] = true
	}
	var rest []Issue
	for _, i := range a {
		if !there[i.ID] {
			rest = append(rest, i)
		}
	}
	return rest
}

// Closed says why the issue is not an open one any more, or "".
func (i Issue) Closed() string {
	switch i.State.Type {
	case "completed", "canceled", "duplicate":
		return "finished"
	}
	if i.ArchivedAt != "" {
		return "archived or deleted"
	}
	return ""
}
