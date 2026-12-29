// Package tracker is zk's one front door to where work is tracked: issues,
// statuses, comments, projects, and whose key it is. It is an
// anti-corruption layer. Behind it, internal/tracker/internal/ speaks only
// the service's own words: client calls the service and decodes its
// responses; response holds its own structs; issue holds zk's readings of an
// issue; changes says what changed since the last poll; and storage keeps
// rows. In front of it, zk sees only this file's types, in zk's words, and
// the service's own words only as text for showing. Each command_ and query_
// file is one piece that translates; cmd/zk hands each piece only to the part
// that needs it. It only reads the service.
//
// No piece reads the keychain or the environment. UserQuery, zk auth's piece,
// is handed the key that it checks; PollCommand and ProjectsQuery get the key
// each time they ask, with the Key that cmd/zk made them with. The key goes
// into the Authorization header and nowhere else.
package tracker

import (
	"context"
	"time"

	"github.com/spacelions/zhongkui/internal/tracker/internal/client"
)

// Service is what people call the service behind this door, for text that
// reports what it handed over.
const Service = client.Service

// Key is how a piece gets the service's key when a question to it needs it:
// cmd/zk hands each piece the one that its user gets the key with.
type Key func(context.Context) (string, error)

// ErrRefused means that the service refused the key as unauthorized; the
// service names itself in its text.
var ErrRefused = client.ErrRefused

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
