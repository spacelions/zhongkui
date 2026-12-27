// This file holds the shapes of Linear's answers on projects, issues, status
// history, and comments, separated from the queries in issue.go. Its fields
// match Linear's JSON so zk can store each answer whole, find when an issue
// last changed status, keep reply links, and tell when a list was cut short.

package linear

import (
	"cmp"
	"time"
)

// Project is a Linear project.
type Project struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// State is a Linear workflow state.
type State struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

// PreviousPage says whether a backward-paged list has earlier entries.
type PreviousPage struct {
	HasPreviousPage bool `json:"hasPreviousPage,omitempty"`
}

// StateChange is one entry of an issue's status history.
type StateChange struct {
	StartedAt time.Time `json:"startedAt"`
	EndedAt   time.Time `json:"endedAt,omitzero"`
	State     State     `json:"state,omitzero"`
}

// StateHistory holds an issue's recent status transitions and whether earlier
// entries were not returned.
type StateHistory struct {
	Nodes    []StateChange `json:"nodes"`
	PageInfo PreviousPage  `json:"pageInfo,omitzero"`
}

// Issue is an issue as Linear answers it. Its JSON form has the field names of
// that answer.
type Issue struct {
	ID            string `json:"id"`
	Identifier    string `json:"identifier"`
	Title         string `json:"title"`
	URL           string `json:"url"`
	Description   string `json:"description"`
	PriorityLabel string `json:"priorityLabel"`
	// ArchivedAt is when the issue was archived or deleted, or "".
	ArchivedAt string `json:"archivedAt"`
	State      struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"state"`
	// Project is zero for an issue that is in none.
	Project          Project          `json:"project"`
	ProjectMilestone milestone        `json:"projectMilestone"`
	StateHistory     StateHistory     `json:"stateHistory"`
	Relations        page[relation]   `json:"relations"`
	InverseRelations page[relation]   `json:"inverseRelations"`
	Attachments      page[attachment] `json:"attachments"`
	Comments         page[Comment]    `json:"comments"`
	CreatedAt        time.Time        `json:"createdAt"`
	// AddedToProjectAt is when it last came into its project.
	AddedToProjectAt time.Time `json:"addedToProjectAt"`
	Creator          named     `json:"creator"`
}

// named is something of which zk asks the name only.
type named struct {
	Name string `json:"name"`
}

// milestone is the milestone of an issue's project.
type milestone struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

// relation links an issue to another one: RelatedIssue in a relation of the
// issue, and Issue in an inverse one.
type relation struct {
	Type         string     `json:"type"`
	Issue        identified `json:"issue"`
	RelatedIssue identified `json:"relatedIssue"`
}

// identified is another issue, by the ID that people use.
type identified struct {
	Identifier string `json:"identifier"`
}

// attachment is a link on an issue.
type attachment struct {
	URL string `json:"url"`
	ID  string `json:"id"`
}

// CommentParent identifies the comment that a reply belongs to.
type CommentParent struct {
	ID string `json:"id"`
}

// Comment is one comment on an issue.
type Comment struct {
	Body         string    `json:"body"`
	CreatedAt    time.Time `json:"createdAt"`
	User         named     `json:"user"`
	BotActor     named     `json:"botActor"`
	ExternalUser named     `json:"externalUser"`
	ID           string    `json:"id"`
	URL          string    `json:"url"`
	// EditedAt is when its author last edited it, or zero.
	EditedAt time.Time `json:"editedAt"`
	// SourceActor is the program that it came through, or nil.
	SourceActor *named `json:"sourceActor"`
	// Parent is the comment that a reply belongs to, or nil.
	Parent *CommentParent `json:"parent,omitempty"`
}

// Author returns the name of who wrote the comment, or "" when Linear names
// nobody.
func (c Comment) Author() string {
	return cmp.Or(c.User.Name, c.BotActor.Name, c.ExternalUser.Name)
}

// Since returns when the issue got its newest status, or the zero time when
// Linear did not say.
func (i Issue) Since() time.Time {
	var newest time.Time
	for _, s := range i.StateHistory.Nodes {
		if s.StartedAt.After(newest) {
			newest = s.StartedAt
		}
	}
	return newest
}

// goesOn reports whether one of the issue's lists has more than came.
func (i Issue) goesOn() bool {
	return i.otherListsGoOn() ||
		i.Comments.PageInfo.HasNextPage ||
		i.StateHistory.PageInfo.HasPreviousPage
}

// otherListsGoOn reports whether relations, inverse relations or attachments
// have more than came.
func (i Issue) otherListsGoOn() bool {
	return i.Relations.PageInfo.HasNextPage ||
		i.InverseRelations.PageInfo.HasNextPage ||
		i.Attachments.PageInfo.HasNextPage
}
