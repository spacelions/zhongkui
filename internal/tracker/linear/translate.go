package linear

import (
	"cmp"
	"fmt"
	"regexp"
	"time"

	"github.com/spacelions/zhongkui/internal/tracker"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/response"
)

// pullRequestLink matches a GitHub pull request URL on an issue attachment.
var pullRequestLink = regexp.MustCompile(
	`^https://github\.com/[\w.-]+/[\w.-]+/pull/[0-9]+$`,
)

// translateIssues converts Linear issues into validated tracker issues.
func translateIssues(items []response.LinearIssue) ([]tracker.Issue, error) {
	issues := make([]tracker.Issue, 0, len(items))
	for _, item := range items {
		out, err := translateIssue(item)
		if err != nil {
			return nil, err
		}
		issues = append(issues, out)
	}
	return issues, nil
}

// translateIssue converts one Linear issue response into a tracker.Issue.
func translateIssue(i response.LinearIssue) (tracker.Issue, error) {
	archivedAt, err := parseArchivedAt(i.ID, i.ArchivedAt)
	if err != nil {
		return tracker.Issue{}, err
	}
	fields := tracker.IssueFields{
		ID: i.ID, Identifier: i.Identifier, Title: i.Title, URL: i.URL,
		Description: i.Description, Priority: i.PriorityLabel,
		State: tracker.State{
			Name: i.State.Name, TypeText: i.State.Type,
			Finished: isFinished(i.State.Type),
		},
		Project: tracker.Project(i.Project),
		Milestone: tracker.Milestone{
			ID: i.ProjectMilestone.ID, Name: i.ProjectMilestone.Name,
		},
		Creator: i.Creator.Name, CreatedAt: i.CreatedAt,
		AddedToProjectAt: i.AddedToProjectAt, ArchivedAt: archivedAt,
		CutShort: cutShort(i),
	}
	for _, s := range i.StateHistory.Nodes {
		fields.History = append(fields.History, tracker.StateChange{
			StartedAt: s.StartedAt, EndedAt: s.EndedAt,
			State: tracker.State{
				Name: s.State.Name, TypeText: s.State.Type,
				Finished: isFinished(s.State.Type),
			},
		})
	}
	for _, r := range i.Relations.Nodes {
		fields.Links = append(fields.Links, tracker.Link{
			Text: r.Type, Identifier: r.RelatedIssue.Identifier,
			Blocks: r.Type == "blocks",
		})
	}
	for _, r := range i.InverseRelations.Nodes {
		fields.LinkedFrom = append(fields.LinkedFrom, tracker.Link{
			Text: r.Type, Identifier: r.Issue.Identifier,
			Blocks: r.Type == "blocks",
		})
	}
	for _, a := range i.Attachments.Nodes {
		fields.Attachments = append(fields.Attachments, tracker.Attachment{
			ID: a.ID, URL: a.URL, PullRequest: pullRequestLink.MatchString(a.URL),
		})
	}
	for _, c := range i.Comments.Nodes {
		fields.Comments = append(fields.Comments, translateComment(c))
	}
	return tracker.NewIssue(fields)
}

func translateComment(c response.LinearComment) tracker.Comment {
	out := tracker.Comment{
		ID: c.ID, Author: cmp.Or(c.User.Name, c.BotActor.Name, c.ExternalUser.Name),
		Body: c.Body, URL: c.URL, ThroughProgram: c.SourceActor != nil,
		CreatedAt: c.CreatedAt, EditedAt: c.EditedAt,
	}
	if c.Parent != nil {
		out.Parent = c.Parent.ID
	}
	return out
}

func isFinished(stateType string) bool {
	switch stateType {
	case "completed", "canceled", "duplicate":
		return true
	default:
		return false
	}
}

func parseArchivedAt(id, raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("issue %q archivedAt: %w", id, err)
	}
	return t.UTC(), nil
}

func cutShort(i response.LinearIssue) []tracker.List {
	var cut []tracker.List
	for _, list := range []struct {
		goesOn bool
		name   tracker.List
	}{
		{i.StateHistory.PageInfo.HasPreviousPage, tracker.ListHistory},
		{i.Relations.PageInfo.HasNextPage, tracker.ListLinks},
		{i.InverseRelations.PageInfo.HasNextPage, tracker.ListLinkedFrom},
		{i.Attachments.PageInfo.HasNextPage, tracker.ListAttachments},
		{i.Comments.PageInfo.HasNextPage, tracker.ListComments},
	} {
		if list.goesOn {
			cut = append(cut, list.name)
		}
	}
	return cut
}

// translateHistory converts Linear history entries by issue ID into
// vendor-neutral tracker history entries.
func translateHistory(
	entries map[string][]response.LinearHistoryEntry,
) map[string][]tracker.HistoryEntry {
	if len(entries) == 0 {
		return nil
	}
	out := make(map[string][]tracker.HistoryEntry, len(entries))
	for id, list := range entries {
		converted := make([]tracker.HistoryEntry, 0, len(list))
		for _, e := range list {
			converted = append(converted, translateHistoryEntry(e))
		}
		out[id] = converted
	}
	return out
}

func translateHistoryEntry(e response.LinearHistoryEntry) tracker.HistoryEntry {
	entry := tracker.HistoryEntry{
		CreatedAt:          e.CreatedAt,
		Actor:              cmp.Or(e.Actor.Name, e.BotActor.Name),
		ThroughProgram:     e.SourceActor != nil,
		ToTitle:            e.ToTitle,
		DescriptionChanged: e.UpdatedDescription,
		PriorityChanged:    e.ToPriority != nil,
		MilestoneChanged: e.FromProjectMilestone != nil ||
			e.ToProjectMilestone != nil,
		ToStateName:  e.ToState.Name,
		ToProjectID:  e.ToProject.ID,
		AttachmentID: e.AttachmentID,
	}
	for _, rc := range e.RelationChanges {
		kind, action, ok := relationCode(rc.Type)
		if !ok {
			continue
		}
		entry.RelationChanges = append(entry.RelationChanges, tracker.RelationChange{
			Kind: kind, Action: action, Identifier: rc.Identifier,
		})
	}
	return entry
}

func relationCode(code string) (kind, action string, ok bool) {
	switch code {
	case "ax":
		return tracker.RelationBlocks, tracker.RelationAdded, true
	case "rx":
		return tracker.RelationBlocks, tracker.RelationRemoved, true
	case "ab":
		return tracker.RelationBlockedBy, tracker.RelationAdded, true
	case "rb":
		return tracker.RelationBlockedBy, tracker.RelationRemoved, true
	default:
		return "", "", false
	}
}
