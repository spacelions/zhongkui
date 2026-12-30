package following

import "context"

// Reader reads what zk follows at one moment.
type Reader interface {
	// Now returns all that zk follows, read at one moment, or nil when it
	// follows nothing.
	Now(ctx context.Context) (Following, error)
}

// Writer changes what zk follows.
type Writer interface {
	// Follow makes zk follow repository with each project in projects, in
	// place of the projects that it followed the repository with, whatever the
	// repository's case: all of it, or nothing.
	Follow(ctx context.Context, repository string, projects []Project) error
	// Unfollow ends following repository, whatever its case. What zk keeps of
	// its issues and pull requests stays.
	Unfollow(ctx context.Context, repository string) error
}
