// Package linear is zk's one front door to Linear, an anti-corruption layer.
// Behind it, internal/linear/internal/ speaks only Linear's words: client
// calls Linear and decodes its responses; response holds Linear's own
// structs; issue holds zk's readings of an issue; changes says what changed
// since the last poll; and storage keeps rows. In front of it, zk sees only
// this file's types, in zk's words. Each command_ and query_ file is one
// piece that translates; cmd/zk hands each piece only to the part that needs
// it. It only reads Linear.
//
// No piece reads the keychain or the environment. UserQuery, zk auth's piece,
// is handed the key that it checks; PollCommand and ProjectsQuery get the key
// each time they ask, with the Key that cmd/zk made them with. The key goes
// into the Authorization header and nowhere else.
package linear

import (
	"context"
	"errors"
	"time"
)

// Key is how a piece gets Linear's key when a question to Linear needs it:
// cmd/zk hands each piece the one that its user gets the key with.
type Key func(context.Context) (string, error)

// ErrRefused means that Linear refused the key as unauthorized.
var ErrRefused = errors.New("the key was refused by Linear")

// Failure is why a poll of Linear got no response, in zk's words.
type Failure struct {
	// Reason is the failure's text.
	Reason string
	// Until is when Linear said to ask again, or zero.
	Until time.Time
	// BackOff is whether to wait longer each time: after a limit on requests
	// or a server error.
	BackOff bool
	// Redirected is whether Linear sent zk elsewhere, which zk does not follow.
	Redirected bool
}

// User is the user that a key belongs to. It holds the name only: zk auth
// login's output goes on public pull requests.
type User struct {
	Name string
}

// Project is a Linear project.
type Project struct {
	ID   string
	Name string
}

// Poll is what one poll of Linear asks with.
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

// Issue is an issue as Linear last returned it, in zk's words.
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
	// Relations link it to other issues, and InverseRelations other issues
	// to it.
	Relations        []Relation
	InverseRelations []Relation
	Attachments      []Attachment
	Comments         []Comment
	// CutShort names the lists that Linear cut short: "state history",
	// "relations", "inverse relations", "attachments" or "comments".
	CutShort []string
}

// Since returns when the issue got its newest status, or the zero time when
// Linear did not say.
func (i Issue) Since() time.Time {
	var newest time.Time
	for _, s := range i.History {
		if s.StartedAt.After(newest) {
			newest = s.StartedAt
		}
	}
	return newest
}

// State is a workflow state: its name, and its type, such as started.
type State struct {
	Name string
	Type string
}

// StateChange is one entry of an issue's status history.
type StateChange struct {
	// EndedAt is zero for the status that it has.
	StartedAt time.Time
	EndedAt   time.Time
	State     State
}

// Relation links one issue to another, by the other's identifier.
type Relation struct {
	Type       string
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
	// Author is who wrote it, or "" when Linear names nobody.
	Author    string
	Body      string
	URL       string
	CreatedAt time.Time
	// EditedAt is when its author last edited it, or zero.
	EditedAt time.Time
}
