package linear

import (
	"context"
	"errors"
	"time"
)

// Entry is one entry of an issue's history: who changed what, and when. A field
// of a thing that it did not change is zero.
type Entry struct {
	CreatedAt time.Time `json:"createdAt"`
	Actor     named     `json:"actor"`
	BotActor  named     `json:"botActor"`
	// SourceActor is the program that the change came through, or nil.
	SourceActor        *named `json:"sourceActor"`
	ToTitle            string `json:"toTitle"`
	UpdatedDescription bool   `json:"updatedDescription"`
	// ToPriority is nil when the priority did not change; 0 is no priority.
	ToPriority *float64 `json:"toPriority"`
	ToState    named    `json:"toState"`
	ToProject  struct {
		ID string `json:"id"`
	} `json:"toProject"`
	FromProjectMilestone *milestone `json:"fromProjectMilestone"`
	ToProjectMilestone   *milestone `json:"toProjectMilestone"`
	// AttachmentID is the ID of a link that was added.
	AttachmentID string `json:"attachmentId"`
	// RelationChanges says for another issue what became of its relation: ax
	// and rx that this issue blocks it or no longer does, ab and rb that it
	// blocks this one or no longer does.
	RelationChanges []struct {
		Type       string `json:"type"`
		Identifier string `json:"identifier"`
	} `json:"relationChanges"`
}

const historyQuery = `query($filter: IssueFilter!, $after: String) {
  list: issues(filter: $filter, includeArchived: true, first: 10,
    after: $after) {
    pageInfo { hasNextPage endCursor }
    nodes {
      id
      history(first: 50) { nodes {
        createdAt actor { name } botActor { name } sourceActor { name }
        toTitle updatedDescription toPriority toState { name } toProject { id }
        fromProjectMilestone { id } toProjectMilestone { id }
        attachmentId relationChanges { type identifier }
      } }
    }
  }
}`

// Histories returns the newest entries of the history of each issue with these
// IDs, newest first, by the issue's ID. An answer that leaves out an issue, its
// ID or its entries is an error, never a history with nothing in it.
func (c Client) Histories(
	ctx context.Context, key string, ids []string,
) (map[string][]Entry, error) {
	const doing = "asking Linear for the history of issues"
	type history struct {
		ID      string `json:"id"`
		History *struct {
			Nodes []Entry `json:"nodes"`
		} `json:"history"`
	}
	all, err := pages[history](ctx, c, key, question{
		doing: doing, query: historyQuery,
		variables: map[string]any{"filter": byID(ids...)},
	})
	if err != nil {
		return nil, err
	}
	entries := map[string][]Entry{}
	for _, h := range all {
		if h.History != nil && h.History.Nodes != nil {
			entries[h.ID] = h.History.Nodes
		}
	}
	for _, id := range ids {
		if _, there := entries[id]; !there {
			return nil, errors.New(doing + ": the answer leaves out an issue " +
				"or its history")
		}
	}
	return entries, nil
}
