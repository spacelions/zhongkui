// Package storage keeps the record of each poll, in the rows linear and
// github of zk's table state, and reads what zk follows with it. It is the
// one room behind the polling door that uses the store; the door hands it
// the store.
package storage

import (
	"context"

	"github.com/spacelions/zhongkui/internal/store"
)

// Poll is the record of the last poll of one outside service.
type Poll = store.Poll

// Followed is one repository that zk follows with one Linear project.
type Followed = store.Followed

// The rows of the record of each service.
const (
	Linear = store.Linear
	GitHub = store.GitHub
)

// Kept is what polling reads: what zk follows, and the record of the last
// poll of each service.
type Kept struct {
	// Following is all that zk follows, only to be compared and copied.
	Following []Followed
	// Projects are the followed Linear projects, each once, and Repositories
	// the followed repositories, each once whatever their case.
	Projects     []string
	Repositories []string
	Linear       Poll
	GitHub       Poll
}

// Read returns what s keeps of what zk follows and of each poll.
func Read(ctx context.Context, s store.Store) (Kept, error) {
	state, err := store.ReadState(ctx, s)
	if err != nil {
		return Kept{}, err
	}
	return Kept{
		Following: state.Following, Projects: state.Projects(),
		Repositories: state.Repositories(), Linear: state.Linear,
		GitHub: state.GitHub,
	}, nil
}

// Keep keeps p in s as the record of the service whose row is name.
func Keep(ctx context.Context, s store.Store, name string, p Poll) error {
	return s.KeepPoll(ctx, name, p)
}
