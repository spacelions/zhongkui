package linear

import (
	"context"
	"errors"

	"github.com/spacelions/zhongkui/internal/tracker"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/client"
)

// UserQuery asks the service whose a key is; zk auth gets one.
type UserQuery struct {
	client client.Client
}

// NewUserQuery returns a UserQuery for the API at baseURL, which cmd/zk reads
// from the environment.
func NewUserQuery(baseURL string) UserQuery {
	return UserQuery{client: client.New(baseURL)}
}

// Of returns the user that key belongs to: it is handed the key, since
// checking a key is what zk auth does. A key that Linear refuses gives
// tracker.ErrRefused.
func (q UserQuery) Of(ctx context.Context, key string) (tracker.User, error) {
	user, err := q.client.Viewer(ctx, key)
	if errors.Is(err, client.ErrRefused) {
		return tracker.User{}, tracker.ErrRefused
	}
	return tracker.User{Name: user.Name}, err
}
