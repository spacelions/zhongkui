// Package tracker defines zk's vendor-neutral tracker domain: pure issue,
// project, comment, user, poll, failure, and issue-key values. Concrete
// adapters under internal/tracker/ translate vendor protocols into these types
// and are wired only in cmd/zk. Callers declare the narrow interfaces they
// call.
package tracker

import (
	"errors"
	"time"
)

// ErrRefused means that the tracker refused the key as unauthorized. A
// key-lookup piece returns it when checking a key; other pieces return the
// adapter's failure message.
var ErrRefused = errors.New("the key was refused")

// Failure is why a poll of the service got no response, in zk's words.
type Failure struct {
	// Reason is the failure's text.
	Reason string
	// Until is when the service said to ask again, or zero.
	Until time.Time
	// BackOff is whether to wait longer each time: after a limit on requests
	// or a server error.
	BackOff bool
	// Redirected is whether the service sent zk elsewhere, which zk does not
	// follow.
	Redirected bool
}

// User is the user that a key belongs to. It holds the name only: zk auth
// login's output goes on public pull requests.
type User struct {
	Name string
}

// Project is a project of the service.
type Project struct {
	ID   string
	Name string
}

// Poll is what one poll of the service asks with.
type Poll struct {
	// Projects are the IDs of the projects followed, each once.
	Projects []string
	// From has, by its ID, the time from which a change in each project
	// counts; a project that it does not have gives no change.
	From map[string]time.Time
	// ChangedSince is from when to ask for changed issues, or zero; Asked is
	// when the poll began.
	ChangedSince time.Time
	Asked        time.Time
}

// Issue is an issue as the service last returned it, in zk's words.
type Issue struct {
	// Identifier is the ID that people use, such as SPA-1.
	Identifier  string
	Title       string
	URL         string
	Description string
	// Priority is its name, such as High.
	Priority string
	State    State
	// Project is zero for an issue that is in none.
	Project Project
	// Milestone and Creator are names, or "".
	Milestone string
	Creator   string
	CreatedAt time.Time
	// History is its recent status changes.
	History []StateChange
	// Links link it to other issues, and LinkedFrom other issues to it.
	Links       []Link
	LinkedFrom  []Link
	Attachments []Attachment
	Comments    []Comment
	// CutShort names the lists that the service cut short.
	CutShort []List
}

// List names a list of an issue that the service can cut short.
type List string

// The lists that can be cut short.
const (
	ListHistory     List = "state history"
	ListLinks       List = "relations"
	ListLinkedFrom  List = "inverse relations"
	ListAttachments List = "attachments"
	ListComments    List = "comments"
)

// Since returns when the issue got its newest status, or the zero time when
// the service did not say.
func (i Issue) Since() time.Time {
	var newest time.Time
	for _, s := range i.History {
		if s.StartedAt.After(newest) {
			newest = s.StartedAt
		}
	}
	return newest
}

// State is a status: its name, and the service's own word for its type,
// such as started, for showing only.
type State struct {
	Name     string
	TypeText string
}

// StateChange is one entry of an issue's status history.
type StateChange struct {
	// EndedAt is zero for the status that it has.
	StartedAt time.Time
	EndedAt   time.Time
	State     State
}

// Link links one issue to another, by the other's identifier.
type Link struct {
	// Text is the service's own word for the link, such as blocks, for
	// showing only.
	Text       string
	Identifier string
}

// Attachment is a link on an issue.
type Attachment struct {
	ID  string
	URL string
}

// Comment is one comment on an issue.
type Comment struct {
	ID string
	// Parent is the ID of the comment that it replies to, or "".
	Parent string
	// Author is who wrote it, or "" when the service names nobody.
	Author    string
	Body      string
	URL       string
	CreatedAt time.Time
	// EditedAt is when its author last edited it, or zero.
	EditedAt time.Time
}
