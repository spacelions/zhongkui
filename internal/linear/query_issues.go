package linear

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/linear/internal/client"
	"github.com/spacelions/zhongkui/internal/linear/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
)

// IssuesQuery reads the issues that the Linear part kept, in zk's words; the
// review runner and the dashboard get one.
type IssuesQuery struct {
	store store.Store
}

// NewIssuesQuery returns an IssuesQuery that reads what s keeps.
func NewIssuesQuery(s store.Store) IssuesQuery {
	return IssuesQuery{store: s}
}

// Open returns the kept open issues of projects. With no project it reads
// nothing.
func (q IssuesQuery) Open(
	ctx context.Context, projects []string,
) ([]Issue, error) {
	return q.read(ctx, projects, storage.Open)
}

// All returns the kept issues of projects, open or not, by ID. With no
// project it reads nothing.
func (q IssuesQuery) All(
	ctx context.Context, projects []string,
) ([]Issue, error) {
	return q.read(ctx, projects, storage.All)
}

// read returns the issues of projects that kept reads, in zk's words, and
// none without asking when there is no project.
func (q IssuesQuery) read(
	ctx context.Context, projects []string,
	kept func(context.Context, bun.IDB, []string) ([]client.Issue, error),
) ([]Issue, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	var issues []client.Issue
	err := q.store.Read(ctx, func(ctx context.Context, db bun.IDB) error {
		var rErr error
		issues, rErr = kept(ctx, db, projects)
		return rErr
	})
	return translated(issues), err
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
