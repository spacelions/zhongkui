package linear

import (
	"context"
	"errors"

	"github.com/spacelions/zhongkui/internal/linear/internal/client"
)

// UserQuery asks Linear whose a key is; zk auth gets one.
type UserQuery struct {
	client client.Client
}

// NewUserQuery returns a UserQuery for the API at baseURL, the value of
// LINEAR_API_URL.
func NewUserQuery(baseURL string) UserQuery {
	return UserQuery{client: client.New(baseURL)}
}

// Of returns the user that key belongs to: it is handed the key, since
// checking a key is what zk auth does. A key that Linear refuses gives
// ErrRefused.
func (q UserQuery) Of(ctx context.Context, key string) (User, error) {
	user, err := q.client.Viewer(ctx, key)
	if errors.Is(err, client.ErrRefused) {
		return User{}, ErrRefused
	}
	return User{Name: user.Name}, err
}
