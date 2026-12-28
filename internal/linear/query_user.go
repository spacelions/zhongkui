package linear

import "context"

// UserQuery asks Linear whose a key is; zk auth gets one.
type UserQuery struct {
	client Client
}

// NewUserQuery returns a UserQuery for the API at baseURL, the value of
// LINEAR_API_URL.
func NewUserQuery(baseURL string) UserQuery {
	return UserQuery{client: New(baseURL)}
}

// Of returns the user that key belongs to: it is handed the key, since
// checking a key is what zk auth does. A key that Linear refuses gives
// ErrRefused.
func (q UserQuery) Of(ctx context.Context, key string) (User, error) {
	return q.client.Viewer(ctx, key)
}
