package linear

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/linear/internal/client"
	"github.com/spacelions/zhongkui/internal/linear/internal/storage"
)

// IssuesQuery reads the kept issues, in zk's words, inside a read of the
// store; the review runner and the dashboard get one. Its reads have the
// shapes of the store's read functions, so that a caller hands the store the
// read and never holds the database.
type IssuesQuery struct{}

// NewIssuesQuery returns an IssuesQuery.
func NewIssuesQuery() IssuesQuery {
	return IssuesQuery{}
}

// Open returns, inside db, the kept open issues of projects.
func (IssuesQuery) Open(
	ctx context.Context, db bun.IDB, projects []string,
) ([]Issue, error) {
	kept, err := storage.Open(ctx, db, projects)
	return translated(kept), err
}

// All returns, inside db, the kept issues of projects, open or not, by ID.
func (IssuesQuery) All(
	ctx context.Context, db bun.IDB, projects []string,
) ([]Issue, error) {
	kept, err := storage.All(ctx, db, projects)
	return translated(kept), err
}

// Named returns, inside db, the kept issues of projects, open or not, whose
// identifier is identifier, whatever its case, by ID.
func (IssuesQuery) Named(
	ctx context.Context, db bun.IDB, projects []string, identifier string,
) ([]Issue, error) {
	kept, err := storage.Named(ctx, db, projects, identifier)
	return translated(kept), err
}

// translated returns kept in zk's words.
func translated(kept []client.Issue) []Issue {
	issues := make([]Issue, 0, len(kept))
	for _, i := range kept {
		issues = append(issues, translatedIssue(i))
	}
	return issues
}

// translatedIssue returns i in zk's words.
func translatedIssue(i client.Issue) Issue {
	out := Issue{
		Identifier: i.Identifier, Title: i.Title, URL: i.URL,
		Description: i.Description, Priority: i.PriorityLabel,
		State:   State{Name: i.State.Name, Type: i.State.Type},
		Project: Project(i.Project), Milestone: i.ProjectMilestone.Name,
		Creator: i.Creator.Name, CreatedAt: i.CreatedAt, CutShort: cutShort(i),
	}
	for _, s := range i.StateHistory.Nodes {
		out.History = append(out.History, StateChange{
			StartedAt: s.StartedAt, EndedAt: s.EndedAt, State: State(s.State),
		})
	}
	for _, r := range i.Relations.Nodes {
		out.Relations = append(out.Relations,
			Relation{Type: r.Type, Identifier: r.RelatedIssue.Identifier})
	}
	for _, r := range i.InverseRelations.Nodes {
		out.InverseRelations = append(out.InverseRelations,
			Relation{Type: r.Type, Identifier: r.Issue.Identifier})
	}
	for _, a := range i.Attachments.Nodes {
		out.Attachments = append(out.Attachments,
			Attachment{ID: a.ID, URL: a.URL})
	}
	for _, c := range i.Comments.Nodes {
		out.Comments = append(out.Comments, translatedComment(c))
	}
	return out
}

// translatedComment returns c in zk's words.
func translatedComment(c client.Comment) Comment {
	out := Comment{
		ID: c.ID, Author: c.Author(), Body: c.Body, URL: c.URL,
		CreatedAt: c.CreatedAt, EditedAt: c.EditedAt,
	}
	if c.Parent != nil {
		out.Parent = c.Parent.ID
	}
	return out
}

// cutShort names the lists of i that Linear cut short.
func cutShort(i client.Issue) []string {
	var cut []string
	for _, list := range []struct {
		goesOn bool
		name   string
	}{
		{i.StateHistory.PageInfo.HasPreviousPage, "state history"},
		{i.Relations.PageInfo.HasNextPage, "relations"},
		{i.InverseRelations.PageInfo.HasNextPage, "inverse relations"},
		{i.Attachments.PageInfo.HasNextPage, "attachments"},
		{i.Comments.PageInfo.HasNextPage, "comments"},
	} {
		if list.goesOn {
			cut = append(cut, list.name)
		}
	}
	return cut
}
