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

// Of returns the name of the user that key belongs to, and whether the service
// refused the key as unauthorized: it is handed the key, since checking a key
// is what zk auth does. It gives the name only: zk auth login's output goes on
// public pull requests. A refused key gives no name and no error.
func (q UserQuery) Of(
	ctx context.Context, key string,
) (name string, refused bool, err error) {
	user, err := q.client.Viewer(ctx, key)
	if errors.Is(err, client.ErrRefused) {
		return "", true, nil
	}
	return user.Name, false, err
}
