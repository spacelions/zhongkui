package tracker

import (
	"context"
	"errors"

	"github.com/spacelions/zhongkui/internal/tracker/internal/client"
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
// checking a key is what zk auth does. A key that the service refuses gives
// ErrRefused.
func (q UserQuery) Of(ctx context.Context, key string) (User, error) {
	user, err := q.client.Viewer(ctx, key)
	if errors.Is(err, client.ErrRefused) {
		return User{}, ErrRefused
	}
	return User{Name: user.Name}, err
}
