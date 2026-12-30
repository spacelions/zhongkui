package client

import (
	"context"
	"errors"

	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/response"
)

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
// IDs, newest first, by the issue's ID. A response that leaves out an issue,
// its ID or its entries is an error, never a history with nothing in it.
func (c Client) Histories(
	ctx context.Context, key string, ids []string,
) (map[string][]response.LinearHistoryEntry, error) {
	const doing = "asking Linear for the history of issues"
	type history struct {
		ID      string `json:"id"`
		History *struct {
			Nodes []response.LinearHistoryEntry `json:"nodes"`
		} `json:"history"`
	}
	all, err := pages[history](ctx, c, key, question{
		doing: doing, query: historyQuery,
		variables: map[string]any{"filter": byID(ids...)},
	})
	if err != nil {
		return nil, err
	}
	entries := map[string][]response.LinearHistoryEntry{}
	for _, h := range all {
		if h.History != nil && h.History.Nodes != nil {
			entries[h.ID] = h.History.Nodes
		}
	}
	for _, id := range ids {
		if _, there := entries[id]; !there {
			return nil, errors.New(doing + ": the response leaves out an " +
				"issue or its history")
		}
	}
	return entries, nil
}
