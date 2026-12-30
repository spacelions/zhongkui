package client

import (
	"context"
	"errors"
	"maps"

	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/response"
)

// pages asks q page after page, and returns the whole list. A response
// without a list or without its nodes is an error, never an empty list: a flow
// would take what is missing for gone. So is a next page without a new cursor,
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
			List *response.LinearPage[T] `json:"list"`
		}
		if err := c.ask(ctx, key, q, &data); err != nil {
			return nil, err
		}
		if data.List == nil || data.List.Nodes == nil {
			return nil, errors.New(q.doing + ": the response has no list")
		}
		all = append(all, data.List.Nodes...)
		info := data.List.PageInfo
		if !info.HasNextPage {
			return all, nil
		}
		if asked[info.EndCursor] {
			return nil, errors.New(
				q.doing + ": the response's next page has no new cursor",
			)
		}
		asked[info.EndCursor] = true
		q.variables["after"] = info.EndCursor
	}
}
