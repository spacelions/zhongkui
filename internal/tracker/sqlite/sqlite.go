// Package sqlite implements package tracker's persistence guarantees against
// zk's issues and changes tables through internal/store. Only cmd/zk/main.go
// wires this store into callers.
package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
	"github.com/spacelions/zhongkui/internal/tracker"
)

const formatVersion = 1

// Store persists vendor-neutral tracker issues in table issues and writes
// change entries through internal/store.ChangeWrite. Use New; the zero value
// can do nothing.
type Store struct {
	store   store.Store
	service string
}

// New returns a Store backed by s that tags change rows with service.
func New(s store.Store, service string) Store {
	return Store{store: s, service: service}
}

// issueRow maps table issues privately. Its name gives the alias issue_row,
// referenced by the conflict predicate that leaves unchanged rows alone.
type issueRow struct {
	bun.BaseModel `bun:"table:issues"`

	ID         string `bun:",pk"`
	Identifier string
	Project    string
	Closed     string
	Issue      string
}

type projectJSON struct {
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
	Milestone        projectJSON       `json:"milestone"`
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

// Open returns open issues matching projects (exact, case-sensitive), ordered
// by ID. It returns nil without querying when projects is empty.
func (s Store) Open(ctx context.Context, projects []string) ([]tracker.Issue, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	return s.query(ctx, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Where("closed = ''").Where("project in (?)", bun.List(projects))
	})
}

// All returns all issues matching projects (exact, case-sensitive), open or
// closed, ordered by ID. It returns nil without querying when projects is empty.
func (s Store) All(ctx context.Context, projects []string) ([]tracker.Issue, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	return s.query(ctx, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Where("project in (?)", bun.List(projects))
	})
}

// ByID returns all issues matching ids (exact, case-sensitive), open or
// closed, ordered by ID. It returns nil without querying when ids is empty.
func (s Store) ByID(ctx context.Context, ids []string) ([]tracker.Issue, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return s.query(ctx, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Where("id in (?)", bun.List(ids))
	})
}

// Save stores issues and changes atomically in one transaction, leaving
// unchanged issue rows untouched. It rejects zero-value issues and a blank
// service name.
func (s Store) Save(
	ctx context.Context, issues []tracker.Issue,
	changed []tracker.Change, asked time.Time,
) error {
	if strings.TrimSpace(s.service) == "" {
		return errors.New("saving issues: blank service")
	}
	writes := make([]store.Write, 0, len(issues)+1)
	for _, iss := range issues {
		if iss.IsZero() {
			return fmt.Errorf("saving issues: %w", tracker.ErrIssue)
		}
		text, err := json.Marshal(encode(iss))
		if err != nil {
			return fmt.Errorf("saving issue %q (%q): %w", iss.ID(), iss.Identifier(), err)
		}
		row := issueRow{
			ID: iss.ID(), Identifier: iss.Identifier(),
			Project: iss.Project().ID, Closed: iss.Closed(), Issue: string(text),
		}
		writes = append(writes, tables.Does(tables.Queries().NewInsert().
			Model(&row).On("CONFLICT (id) DO UPDATE").
			Where("issue_row.identifier <> excluded.identifier "+
				"or issue_row.project <> excluded.project "+
				"or issue_row.closed <> excluded.closed "+
				"or issue_row.issue <> excluded.issue")))
	}
	return s.store.Keep(ctx, append(writes, store.ChangeWrite(changeRows(s.service, changed, asked)))...)
}

func (s Store) query(
	ctx context.Context, where func(*bun.SelectQuery) *bun.SelectQuery,
) ([]tracker.Issue, error) {
	var issues []tracker.Issue
	err := s.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var rows []issueRow
		sel := tables.DB(tx).NewSelect().Model((*issueRow)(nil)).
			Column("id", "identifier", "issue").Order("id")
		if err := where(sel).Scan(ctx, &rows); err != nil {
			return err
		}
		issues = make([]tracker.Issue, 0, len(rows))
		for _, r := range rows {
			iss, err := decode(r)
			if err != nil {
				return err
			}
			issues = append(issues, iss)
		}
		return nil
	})
	return issues, err
}

func encode(i tracker.Issue) issueJSON {
	dto := issueJSON{
		Format: formatVersion, ID: i.ID(), Identifier: i.Identifier(),
		Title: i.Title(), URL: i.URL(), Description: i.Description(),
		Priority: i.Priority(), ArchivedAt: i.ArchivedAt(),
		State: stateJSON(i.State()), Project: projectJSON(i.Project()),
		Milestone: projectJSON(i.Milestone()), Creator: i.Creator(),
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

func changeRows(service string, changed []tracker.Change, noticed time.Time) []store.Change {
	rows := make([]store.Change, 0, len(changed))
	for _, c := range changed {
		rows = append(rows, store.Change{
			Service: service, Item: c.Item, Kind: c.Kind, Old: c.Old, New: c.New, Text: c.Text,
			Who: c.Who, ThroughProgram: c.ThroughProgram, Happened: c.Happened, Noticed: noticed, Link: c.Link,
		})
	}
	return rows
}
