package sqlite

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/spacelions/zhongkui/internal/tracker"
)

const formatVersion = 1

type projectJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type milestoneJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type stateJSON struct {
	Name     string `json:"name"`
	TypeText string `json:"typeText"`
	Finished bool   `json:"finished"`
}

type stateChangeJSON struct {
	StartedAt time.Time `json:"startedAt,omitzero"`
	EndedAt   time.Time `json:"endedAt,omitzero"`
	State     stateJSON `json:"state"`
}

type linkJSON struct {
	Text       string `json:"text"`
	Identifier string `json:"identifier"`
	Blocks     bool   `json:"blocks"`
}

type attachmentJSON struct {
	ID          string `json:"id"`
	URL         string `json:"url"`
	PullRequest bool   `json:"pullRequest"`
}

type commentJSON struct {
	ID             string    `json:"id"`
	Parent         string    `json:"parent"`
	Author         string    `json:"author"`
	ThroughProgram bool      `json:"throughProgram"`
	Body           string    `json:"body"`
	URL            string    `json:"url"`
	CreatedAt      time.Time `json:"createdAt,omitzero"`
	EditedAt       time.Time `json:"editedAt,omitzero"`
}

type issueJSON struct {
	Format           int               `json:"format"`
	ID               string            `json:"id"`
	Identifier       string            `json:"identifier"`
	Title            string            `json:"title"`
	URL              string            `json:"url"`
	Description      string            `json:"description"`
	Priority         string            `json:"priority"`
	ArchivedAt       time.Time         `json:"archivedAt,omitzero"`
	State            stateJSON         `json:"state"`
	Project          projectJSON       `json:"project"`
	Milestone        milestoneJSON     `json:"milestone"`
	Creator          string            `json:"creator"`
	CreatedAt        time.Time         `json:"createdAt,omitzero"`
	AddedToProjectAt time.Time         `json:"addedToProjectAt,omitzero"`
	History          []stateChangeJSON `json:"history"`
	Links            []linkJSON        `json:"links"`
	LinkedFrom       []linkJSON        `json:"linkedFrom"`
	Attachments      []attachmentJSON  `json:"attachments"`
	Comments         []commentJSON     `json:"comments"`
	CutShort         []tracker.List    `json:"cutShort"`
}

func encode(i tracker.Issue) issueJSON {
	dto := issueJSON{
		Format: formatVersion, ID: i.ID(), Identifier: i.Identifier(),
		Title: i.Title(), URL: i.URL(), Description: i.Description(),
		Priority: i.Priority(), ArchivedAt: i.ArchivedAt(),
		State: stateJSON(i.State()), Project: projectJSON(i.Project()),
		Milestone: milestoneJSON(i.Milestone()), Creator: i.Creator(),
		CreatedAt: i.CreatedAt(), AddedToProjectAt: i.AddedToProjectAt(),
		CutShort: i.CutShort(),
	}
	for _, h := range i.History() {
		dto.History = append(dto.History, stateChangeJSON{
			StartedAt: h.StartedAt, EndedAt: h.EndedAt, State: stateJSON(h.State),
		})
	}
	for _, l := range i.Links() {
		dto.Links = append(dto.Links, linkJSON(l))
	}
	for _, l := range i.LinkedFrom() {
		dto.LinkedFrom = append(dto.LinkedFrom, linkJSON(l))
	}
	for _, a := range i.Attachments() {
		dto.Attachments = append(dto.Attachments, attachmentJSON(a))
	}
	for _, c := range i.Comments() {
		dto.Comments = append(dto.Comments, commentJSON{
			ID: c.ID, Parent: c.Parent, Author: c.Author,
			ThroughProgram: c.ThroughProgram, Body: c.Body, URL: c.URL,
			CreatedAt: c.CreatedAt, EditedAt: c.EditedAt,
		})
	}
	return dto
}

func decode(r issueRow) (tracker.Issue, error) {
	fail := func(err error) (tracker.Issue, error) {
		return tracker.Issue{}, fmt.Errorf(
			"stored issue %q (%q): a stored JSON text: %w", r.ID, r.Identifier, err,
		)
	}
	var dto issueJSON
	if err := json.Unmarshal([]byte(r.Issue), &dto); err != nil {
		return fail(err)
	}
	if dto.Format != formatVersion {
		return fail(fmt.Errorf("unsupported format %d", dto.Format))
	}
	if dto.ID != r.ID {
		return fail(fmt.Errorf("id %q does not match row", dto.ID))
	}
	fields := tracker.IssueFields{
		ID: dto.ID, Identifier: dto.Identifier, Title: dto.Title, URL: dto.URL,
		Description: dto.Description, Priority: dto.Priority, ArchivedAt: dto.ArchivedAt,
		State: tracker.State(dto.State), Project: tracker.Project(dto.Project),
		Milestone: tracker.Milestone(dto.Milestone), Creator: dto.Creator,
		CreatedAt: dto.CreatedAt, AddedToProjectAt: dto.AddedToProjectAt,
	}
	if len(dto.CutShort) > 0 {
		fields.CutShort = dto.CutShort
	}
	for _, h := range dto.History {
		fields.History = append(fields.History, tracker.StateChange{
			StartedAt: h.StartedAt, EndedAt: h.EndedAt, State: tracker.State(h.State),
		})
	}
	for _, l := range dto.Links {
		fields.Links = append(fields.Links, tracker.Link(l))
	}
	for _, l := range dto.LinkedFrom {
		fields.LinkedFrom = append(fields.LinkedFrom, tracker.Link(l))
	}
	for _, a := range dto.Attachments {
		fields.Attachments = append(fields.Attachments, tracker.Attachment(a))
	}
	for _, c := range dto.Comments {
		fields.Comments = append(fields.Comments, tracker.Comment{
			ID: c.ID, Parent: c.Parent, Author: c.Author, Body: c.Body, URL: c.URL,
			ThroughProgram: c.ThroughProgram, CreatedAt: c.CreatedAt, EditedAt: c.EditedAt,
		})
	}
	iss, err := tracker.NewIssue(fields)
	if err != nil {
		return fail(err)
	}
	return iss, nil
}
