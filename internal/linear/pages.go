package linear

import (
	"context"
	"errors"
	"maps"
)

// page is one page of a list, which every query for a list calls list.
type page[T any] struct {
	PageInfo pageInfo `json:"pageInfo"`
	Nodes    []T      `json:"nodes"`
}

// pageInfo says whether a list goes on, and from where.
type pageInfo struct {
	HasNextPage bool   `json:"hasNextPage"`
	EndCursor   string `json:"endCursor"`
}

// pages asks q page after page, and returns the whole list. An answer without
// a list or without its nodes is an error, never an empty list: a flow would
// take what is missing for gone. So is a next page without a new cursor,
// which would never end.
func pages[T any](
	ctx context.Context, c Client, key string, q question,
) ([]T, error) {
	var all []T
	q.variables = maps.Clone(q.variables)
	if q.variables == nil {
		q.variables = map[string]any{}
	}
	asked := map[string]bool{"": true}
	for {
		var data struct {
			List *page[T] `json:"list"`
		}
		if err := c.ask(ctx, key, q, &data); err != nil {
			return nil, err
		}
		if data.List == nil || data.List.Nodes == nil {
			return nil, errors.New(q.doing + ": the answer has no list")
		}
		all = append(all, data.List.Nodes...)
		info := data.List.PageInfo
		if !info.HasNextPage {
			return all, nil
		}
		if asked[info.EndCursor] {
			return nil, errors.New(
				q.doing + ": the answer's next page has no new cursor",
			)
		}
		asked[info.EndCursor] = true
		q.variables["after"] = info.EndCursor
	}
}
