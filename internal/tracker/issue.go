// Package tracker defines zk's vendor-neutral, storage-free domain model for
// work items: issues, issue keys, statuses, links, attachments, comments,
// projects, and poll requests and failures.
//
// Each Issue is identified by its non-blank ID, and each Project by its ID;
// both are compared exactly, letter case included. An Issue's ID, identifier
// and project ID, which zk finds issues by, hold no NUL byte. IssueKey
// matches the identifiers that people use, such as SPA-1, without regard to
// letter case.
// Package internal/tracker/sqlite enforces these guarantees against the real
// table schema, proved by its tests:
//
//   - finding issues by project, the open ones or all of them, or by ID
//     matches exactly, letter case included, and asking for no project or no
//     ID finds none;
//   - keeping issues and the changes found in them is all or nothing, and an
//     issue that did not change stays as it was kept;
//   - an empty Issue is never kept;
//   - reading a kept issue that is damaged, in a form zk does not know, or
//     kept under another ID fails closed with an error naming the issue's ID
//     and identifier;
//   - an issue written in the form that older versions of zk kept is
//     refused, so an older zk still running cannot overwrite a kept issue.
//
// Consumers declare narrow function values or interfaces for the operations
// they need, and cmd/zk/main.go wires concrete adapters.
package tracker

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ErrIssue reports an invalid issue, such as one missing its ID.
var ErrIssue = errors.New("invalid issue")

// Closed reasons for issues that are no longer open.
const (
	ClosedNone     = ""
	ClosedFinished = "finished"
	ClosedArchived = "archived or deleted"
)

// Project is a tracker project.
type Project struct {
	ID   string
	Name string
}

// Milestone is the milestone of an issue's project.
type Milestone struct {
	ID   string
	Name string
}

// List names a list of an issue that an outside service can cut short.
type List string

// The lists that can be cut short.
const (
	ListHistory     List = "state history"
	ListLinks       List = "relations"
	ListLinkedFrom  List = "inverse relations"
	ListAttachments List = "attachments"
	ListComments    List = "comments"
)

// State is a status: its name, the outside service's word for its type,
// such as started, for showing only, and whether it finishes the issue.
type State struct {
	Name     string
	TypeText string
	Finished bool
}

// StateChange is one entry of an issue's status history.
type StateChange struct {
	// EndedAt is zero for the status that the issue currently has.
	StartedAt time.Time
	EndedAt   time.Time
	State     State
}

// Link links one issue to another, by the other's identifier.
type Link struct {
	// Text is the outside service's word for the link, such as blocks, for
	// showing only.
	Text       string
	Identifier string
	Blocks     bool
}

// Attachment is a link on an issue.
type Attachment struct {
	ID          string
	URL         string
	PullRequest bool
}

// Comment is one comment on an issue.
type Comment struct {
	ID string
	// Parent is the ID of the comment that it replies to, or "".
	Parent string
	// Author is who wrote it, or "" when the outside service names nobody.
	Author         string
	Body           string
	URL            string
	ThroughProgram bool
	CreatedAt      time.Time
	// EditedAt is when its author last edited it, or zero.
	EditedAt time.Time
}

// IssueFields carries the fields used to construct an immutable Issue.
type IssueFields struct {
	ID               string
	Identifier       string
	Title            string
	URL              string
	Description      string
	Priority         string
	State            State
	Project          Project
	Milestone        Milestone
	Creator          string
	CreatedAt        time.Time
	AddedToProjectAt time.Time
	ArchivedAt       time.Time
	History          []StateChange
	Links            []Link
	LinkedFrom       []Link
	Attachments      []Attachment
	Comments         []Comment
	CutShort         []List
}

// Issue is an immutable, validated issue snapshot in zk's words. Its zero
// value has no ID and is safe to read as empty.
type Issue struct {
	data IssueFields
}

// NewIssue validates that f.ID is non-blank, that f's ID, identifier and
// project ID hold no NUL byte, and defensively clones all slices.
func NewIssue(f IssueFields) (Issue, error) {
	if strings.TrimSpace(f.ID) == "" {
		return Issue{}, fmt.Errorf("%w: empty ID", ErrIssue)
	}
	for _, field := range []struct{ name, value string }{
		{"ID", f.ID}, {"identifier", f.Identifier}, {"project ID", f.Project.ID},
	} {
		if strings.ContainsRune(field.value, 0) {
			return Issue{}, fmt.Errorf("%w: %s holds a NUL byte", ErrIssue, field.name)
		}
	}
	f.History = slices.Clone(f.History)
	f.Links = slices.Clone(f.Links)
	f.LinkedFrom = slices.Clone(f.LinkedFrom)
	f.Attachments = slices.Clone(f.Attachments)
	f.Comments = slices.Clone(f.Comments)
	f.CutShort = slices.Clone(f.CutShort)
	return Issue{data: f}, nil
}

// ID returns the outside service's stable ID for the issue.
func (i Issue) ID() string { return i.data.ID }

// Identifier returns the ID that people use, such as SPA-1.
func (i Issue) Identifier() string { return i.data.Identifier }

// Title returns the issue title.
func (i Issue) Title() string { return i.data.Title }

// URL returns the issue link.
func (i Issue) URL() string { return i.data.URL }

// Description returns the issue description.
func (i Issue) Description() string { return i.data.Description }

// Priority returns the priority name, such as High.
func (i Issue) Priority() string { return i.data.Priority }

// State returns the current workflow state.
func (i Issue) State() State { return i.data.State }

// Project returns the issue's project, or zero when it is in none.
func (i Issue) Project() Project { return i.data.Project }

// Milestone returns the issue's milestone, or zero when it has none.
func (i Issue) Milestone() Milestone { return i.data.Milestone }

// Creator returns the creator's name, or "".
func (i Issue) Creator() string { return i.data.Creator }

// CreatedAt returns when the issue was created.
func (i Issue) CreatedAt() time.Time { return i.data.CreatedAt }

// AddedToProjectAt returns when the issue last entered its project.
func (i Issue) AddedToProjectAt() time.Time { return i.data.AddedToProjectAt }

// ArchivedAt returns when the issue was archived or deleted, or zero.
func (i Issue) ArchivedAt() time.Time { return i.data.ArchivedAt }

// History returns a defensive copy of the issue's recent status changes.
func (i Issue) History() []StateChange { return slices.Clone(i.data.History) }

// Links returns a defensive copy of the issue's outgoing links.
func (i Issue) Links() []Link { return slices.Clone(i.data.Links) }

// LinkedFrom returns a defensive copy of the issue's incoming links.
func (i Issue) LinkedFrom() []Link { return slices.Clone(i.data.LinkedFrom) }

// Attachments returns a defensive copy of the issue's attachments.
func (i Issue) Attachments() []Attachment {
	return slices.Clone(i.data.Attachments)
}

// Comments returns a defensive copy of the issue's comments.
func (i Issue) Comments() []Comment { return slices.Clone(i.data.Comments) }

// CutShort returns a defensive copy of the lists that were cut short.
func (i Issue) CutShort() []List { return slices.Clone(i.data.CutShort) }

// IsZero reports whether i is the zero Issue.
func (i Issue) IsZero() bool { return i.data.ID == "" }

// Closed returns why i is no longer open, or ClosedNone. A finished state
// takes precedence over ArchivedAt.
func (i Issue) Closed() string {
	if i.data.State.Finished {
		return ClosedFinished
	}
	if !i.data.ArchivedAt.IsZero() {
		return ClosedArchived
	}
	return ClosedNone
}

// WithArchivedAt returns a copy of i with ArchivedAt set to at, or the zero
// Issue when i is zero.
func (i Issue) WithArchivedAt(at time.Time) Issue {
	if i.IsZero() {
		return Issue{}
	}
	next := i.data
	next.ArchivedAt = at
	return Issue{data: next}
}

// Since returns when the issue got its newest status, or the zero time when
// the outside service did not say.
func (i Issue) Since() time.Time {
	var newest time.Time
	for _, s := range i.data.History {
		if s.StartedAt.After(newest) {
			newest = s.StartedAt
		}
	}
	return newest
}
