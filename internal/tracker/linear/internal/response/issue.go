// Package response holds Linear's wire-format structs for projects, issues,
// status history, comments and the pages of a list, as Linear returns them.
// Their JSON field names are Linear's, and they have no methods:
// internal/tracker/linear translates them into tracker domain values.
package response

import "time"

// LinearProject is a Linear project.
type LinearProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// LinearState is a Linear workflow state.
type LinearState struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

// LinearPreviousPage says whether a backward-paged list has earlier entries.
type LinearPreviousPage struct {
	HasPreviousPage bool `json:"hasPreviousPage,omitempty"`
}

// LinearStateChange is one entry of an issue's status history.
type LinearStateChange struct {
	StartedAt time.Time   `json:"startedAt"`
	EndedAt   time.Time   `json:"endedAt,omitzero"`
	State     LinearState `json:"state,omitzero"`
}

// LinearStateHistory holds an issue's recent status transitions and whether
// earlier entries were not returned.
type LinearStateHistory struct {
	Nodes    []LinearStateChange `json:"nodes"`
	PageInfo LinearPreviousPage  `json:"pageInfo,omitzero"`
}

// LinearIssue is an issue as Linear returns it. Its JSON form has the field
// names of Linear's response.
type LinearIssue struct {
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
	Project          LinearProject                `json:"project"`
	ProjectMilestone LinearMilestone              `json:"projectMilestone"`
	StateHistory     LinearStateHistory           `json:"stateHistory"`
	Relations        LinearPage[LinearRelation]   `json:"relations"`
	InverseRelations LinearPage[LinearRelation]   `json:"inverseRelations"`
	Attachments      LinearPage[LinearAttachment] `json:"attachments"`
	Comments         LinearPage[LinearComment]    `json:"comments"`
	CreatedAt        time.Time                    `json:"createdAt"`
	// AddedToProjectAt is when it last came into its project.
	AddedToProjectAt time.Time   `json:"addedToProjectAt"`
	Creator          LinearNamed `json:"creator"`
}

// LinearNamed is something of which zk asks the name only.
type LinearNamed struct {
	Name string `json:"name"`
}

// LinearMilestone is the milestone of an issue's project.
type LinearMilestone struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

// LinearRelation links an issue to another one: RelatedIssue in a relation
// of the issue, and Issue in an inverse one.
type LinearRelation struct {
	Type         string           `json:"type"`
	Issue        LinearIdentified `json:"issue"`
	RelatedIssue LinearIdentified `json:"relatedIssue"`
}

// LinearIdentified is another issue, by the ID that people use.
type LinearIdentified struct {
	Identifier string `json:"identifier"`
}

// LinearAttachment is a link on an issue.
type LinearAttachment struct {
	URL string `json:"url"`
	ID  string `json:"id"`
}

// LinearCommentParent identifies the comment that a reply belongs to.
type LinearCommentParent struct {
	ID string `json:"id"`
}

// LinearComment is one comment on an issue.
type LinearComment struct {
	Body         string      `json:"body"`
	CreatedAt    time.Time   `json:"createdAt"`
	User         LinearNamed `json:"user"`
	BotActor     LinearNamed `json:"botActor"`
	ExternalUser LinearNamed `json:"externalUser"`
	ID           string      `json:"id"`
	URL          string      `json:"url"`
	// EditedAt is when its author last edited it, or zero.
	EditedAt time.Time `json:"editedAt"`
	// SourceActor is the program that it came through, or nil.
	SourceActor *LinearNamed `json:"sourceActor"`
	// Parent is the comment that a reply belongs to, or nil.
	Parent *LinearCommentParent `json:"parent,omitempty"`
}

// LinearPage is one page of a list, which every query for a list calls list.
type LinearPage[T any] struct {
	PageInfo LinearPageInfo `json:"pageInfo"`
	Nodes    []T            `json:"nodes"`
}

// LinearPageInfo says whether a list goes on, and from where.
type LinearPageInfo struct {
	HasNextPage bool   `json:"hasNextPage"`
	EndCursor   string `json:"endCursor"`
}
