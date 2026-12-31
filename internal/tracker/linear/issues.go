package linear

import (
	"context"

	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/issue"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/response"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/storage"
)

// Issues reads the issues that Linear kept, in zk's words; the review runner
// and the dashboard get one.
type Issues struct {
	store store.Store
}

// NewIssues returns an Issues that reads what s keeps.
func NewIssues(s store.Store) Issues {
	return Issues{store: s}
}

// Open returns the kept open issues of projects. With no project it reads
// nothing.
func (q Issues) Open(
	ctx context.Context, projects []string,
) ([]tracker.Issue, error) {
	return q.read(ctx, projects, storage.Open)
}

// All returns the kept issues of projects, open or not, by ID. With no
// project it reads nothing.
func (q Issues) All(
	ctx context.Context, projects []string,
) ([]tracker.Issue, error) {
	return q.read(ctx, projects, storage.All)
}

// read returns the issues of projects that kept reads, in zk's words, and
// none without asking when there is no project.
func (q Issues) read(
	ctx context.Context, projects []string,
	kept func(
		context.Context, store.Store, []string,
	) ([]response.LinearIssue, error),
) ([]tracker.Issue, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	issues, err := kept(ctx, q.store, projects)
	if err != nil {
		return nil, err
	}
	return translated(issues)
}

// translated returns kept in zk's words.
func translated(kept []response.LinearIssue) ([]tracker.Issue, error) {
	issues := make([]tracker.Issue, 0, len(kept))
	for _, i := range kept {
		out, err := translatedIssue(i)
		if err != nil {
			return nil, err
		}
		issues = append(issues, out)
	}
	return issues, nil
}

// translatedIssue returns i in zk's words.
func translatedIssue(i response.LinearIssue) (tracker.Issue, error) {
	fields := tracker.IssueFields{
		ID: i.ID, Identifier: i.Identifier, Title: i.Title, URL: i.URL,
		Description: i.Description, Priority: i.PriorityLabel,
		State:   tracker.State{Name: i.State.Name, TypeText: i.State.Type},
		Project: tracker.Project(i.Project),
		Milestone: tracker.Milestone{
			ID: i.ProjectMilestone.ID, Name: i.ProjectMilestone.Name,
		},
		Creator: i.Creator.Name, CreatedAt: i.CreatedAt,
	}
	for _, list := range issue.CutShort(i) {
		fields.CutShort = append(fields.CutShort, tracker.List(list))
	}
	for _, s := range i.StateHistory.Nodes {
		fields.History = append(fields.History, tracker.StateChange{
			StartedAt: s.StartedAt, EndedAt: s.EndedAt,
			State: tracker.State{Name: s.State.Name, TypeText: s.State.Type},
		})
	}
	for _, r := range i.Relations.Nodes {
		fields.Links = append(fields.Links,
			tracker.Link{Text: r.Type, Identifier: r.RelatedIssue.Identifier})
	}
	for _, r := range i.InverseRelations.Nodes {
		fields.LinkedFrom = append(fields.LinkedFrom,
			tracker.Link{Text: r.Type, Identifier: r.Issue.Identifier})
	}
	for _, a := range i.Attachments.Nodes {
		fields.Attachments = append(fields.Attachments,
			tracker.Attachment{ID: a.ID, URL: a.URL})
	}
	for _, c := range i.Comments.Nodes {
		fields.Comments = append(fields.Comments, translatedComment(c))
	}
	return tracker.NewIssue(fields)
}

// translatedComment returns c in zk's words.
func translatedComment(c response.LinearComment) tracker.Comment {
	out := tracker.Comment{
		ID: c.ID, Author: issue.Author(c), Body: c.Body, URL: c.URL,
		CreatedAt: c.CreatedAt, EditedAt: c.EditedAt,
	}
	if c.Parent != nil {
		out.Parent = c.Parent.ID
	}
	return out
}
