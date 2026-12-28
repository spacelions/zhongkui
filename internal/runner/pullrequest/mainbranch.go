package pullrequest

import (
	"context"
	"errors"
	"strings"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/store"
)

// mainBranches is what was kept of each repository's main branch, by
// lower-case owner/name.
type mainBranches map[string]github.MainBranch

// openWithMainBranches reads the open pull requests through q, and what was
// kept of their repositories' main branches into m, in the same read.
func openWithMainBranches(
	q github.PullRequestsQuery, m mainBranches,
) store.OpenPullRequests[github.PullRequest] {
	return func(
		ctx context.Context, db bun.IDB, repositories []string,
	) ([]github.PullRequest, error) {
		pullRequests, err := q.Open(ctx, db, repositories)
		return pullRequests, errors.Join(err, m.read(ctx, db, q, repositories))
	}
}

// oneWithMainBranch reads one pull request through q, and what was kept of
// its repository's main branch into m, in the same read.
func oneWithMainBranch(
	q github.PullRequestsQuery, m mainBranches,
) store.OnePullRequest[github.PullRequest] {
	return func(
		ctx context.Context, db bun.IDB, repository string, number int,
	) (github.PullRequest, bool, error) {
		p, found, err := q.One(ctx, db, repository, number)
		return p, found, errors.Join(err,
			m.read(ctx, db, q, []string{repository}))
	}
}

// read reads, inside db, what was kept of repositories' main branches through
// q into m.
func (m mainBranches) read(
	ctx context.Context, db bun.IDB, q github.PullRequestsQuery,
	repositories []string,
) error {
	for _, r := range repositories {
		main, ok, err := q.MainBranch(ctx, db, r)
		if err != nil {
			return err
		}
		if ok {
			m[strings.ToLower(r)] = main
		}
	}
	return nil
}
