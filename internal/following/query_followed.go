package following

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/following/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
)

// FollowedQuery tells what zk follows now. zk dashboard, polling's pieces and
// the review runner, through the background service, get one.
type FollowedQuery struct{ store store.Store }

// NewFollowedQuery returns a FollowedQuery that reads what is followed from
// s.
func NewFollowedQuery(s store.Store) FollowedQuery {
	return FollowedQuery{store: s}
}

// Now returns all that zk follows, read at one moment.
func (q FollowedQuery) Now(ctx context.Context) (Following, error) {
	kept, err := storage.Read(ctx, q.store)
	if err != nil {
		return nil, err
	}
	var following Following
	for _, f := range kept {
		following = append(following, Followed(f))
	}
	return following, nil
}

// Projects returns the IDs of the followed projects, each once, sorted.
func (f Following) Projects() []string {
	ids := make([]string, 0, len(f))
	for _, followed := range f {
		ids = append(ids, followed.Project)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// Repositories returns the followed repositories, each once whatever its
// case, sorted.
func (f Following) Repositories() []string {
	names := make([]string, 0, len(f))
	for _, followed := range f {
		names = append(names, followed.Repository)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(
			cmp.Compare(strings.ToLower(a), strings.ToLower(b)),
			cmp.Compare(a, b),
		)
	})
	return slices.CompactFunc(names, strings.EqualFold)
}

// Follows returns whether zk follows repository, whatever its case.
func (f Following) Follows(repository string) bool {
	return slices.ContainsFunc(f, func(followed Followed) bool {
		return strings.EqualFold(followed.Repository, repository)
	})
}
