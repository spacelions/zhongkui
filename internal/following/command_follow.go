package following

import (
	"context"

	"github.com/spacelions/zhongkui/internal/following/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
)

// FollowCommand changes what zk follows. Only zk dashboard gets one, for zk
// dashboard add and remove.
type FollowCommand struct{ store store.Store }

// NewFollowCommand returns a FollowCommand that keeps what is followed in s.
func NewFollowCommand(s store.Store) FollowCommand {
	return FollowCommand{store: s}
}

// Follow makes zk follow repository with each project of following, in
// place of the projects that it followed the repository with, whatever the
// repository's case: all of it, or nothing.
func (c FollowCommand) Follow(
	ctx context.Context, repository string, following []Followed,
) error {
	kept := make([]storage.Followed, 0, len(following))
	for _, f := range following {
		kept = append(kept, storage.Followed(f))
	}
	return storage.Follow(ctx, c.store, repository, kept)
}

// Unfollow ends following repository, whatever its case. What zk keeps of
// its issues and pull requests stays.
func (c FollowCommand) Unfollow(ctx context.Context, repository string) error {
	return storage.Unfollow(ctx, c.store, repository)
}
