package pullrequest

import (
	"context"
	"errors"
	"strings"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/store"
)

// mains is each repository's main metadata, by lower-case owner/name.
type mains map[string]github.Main

// openWithMains reads the open pull requests through q, and the main
// metadata of their repositories into m, in the same read.
func openWithMains(
	q github.PullRequestsQuery, m mains,
) store.OpenPullRequests[github.PullRequest] {
	return func(
		ctx context.Context, db bun.IDB, repositories []string,
	) ([]github.PullRequest, error) {
		pullRequests, err := q.Open(ctx, db, repositories)
		return pullRequests, errors.Join(err, m.read(ctx, db, q, repositories))
	}
}

// oneWithMain reads one pull request through q, and the main metadata of
// its repository into m, in the same read.
func oneWithMain(
	q github.PullRequestsQuery, m mains,
) store.OnePullRequest[github.PullRequest] {
	return func(
		ctx context.Context, db bun.IDB, repository string, number int,
	) (github.PullRequest, bool, error) {
		p, found, err := q.One(ctx, db, repository, number)
		return p, found, errors.Join(err,
			m.read(ctx, db, q, []string{repository}))
	}
}

// read reads, inside db, the main metadata of repositories through q into m.
func (m mains) read(
	ctx context.Context, db bun.IDB, q github.PullRequestsQuery,
	repositories []string,
) error {
	for _, r := range repositories {
		main, ok, err := q.Main(ctx, db, r)
		if err != nil {
			return err
		}
		if ok {
			m[strings.ToLower(r)] = main
		}
	}
	return nil
}
