package store

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/uptrace/bun"
)

// pullRequestRow is a row of the table pull_requests.
type pullRequestRow struct {
	bun.BaseModel `bun:"table:pull_requests"`

	Repository  string `bun:",pk"`
	Number      int    `bun:",pk"`
	Closed      string
	PullRequest document
}

// PullRequest is a pull request to keep: what the database looks it up by,
// and beside that what the service answered, whole.
type PullRequest struct {
	// Repository is its repository, owner/name, and Number the number that
	// people use.
	Repository string
	Number     int
	// Closed says why the pull request is not an open one any more, or is "".
	Closed string
	// Answer is kept as JSON.
	Answer any
}

// ReadList returns the state, the open issues and, read at the same moment, the
// open pull requests of the followed repositories, in no set order. I and P are
// the caller's types for an issue and a pull request: what was kept as each
// Answer is decoded into them.
func ReadList[I, P any](
	ctx context.Context, s Store,
) (View[I], []P, error) {
	var view View[I]
	var pullRequests []P
	err := s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		var texts []string
		err := openPullRequests(tx).
			Where("repository in (?)", followedRepositories(tx)).
			Scan(ctx, &texts)
		var broken error
		pullRequests, broken = decoded[P](texts)
		return errors.Join(view.readOpen(ctx, tx), err, broken)
	})
	return view, pullRequests, err
}

// openPullRequests is the query for the stored pull requests that are open.
func openPullRequests(tx bun.Tx) *bun.SelectQuery {
	return tx.NewSelect().Model((*pullRequestRow)(nil)).Column("pull_request").
		Where("closed = ''")
}

// followedRepositories is the query for the repositories that zk follows.
func followedRepositories(tx bun.Tx) *bun.SelectQuery {
	return tx.NewSelect().Model((*Followed)(nil)).Column("repository")
}

// ReadOpenPullRequests returns the stored open pull requests of the
// repositories with these names, whatever their case, followed or not.
func ReadOpenPullRequests[P any](
	ctx context.Context, s Store, repositories []string,
) ([]P, error) {
	var pullRequests []P
	err := s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		var texts []string
		err := openPullRequests(tx).
			Where("repository in (?)", bun.List(repositories)).
			Scan(ctx, &texts)
		var broken error
		pullRequests, broken = decoded[P](texts)
		return errors.Join(err, broken)
	})
	return pullRequests, err
}

// ReadPullRequests returns the stored pull requests, open or not, that have the
// repository, whatever its case, and the number of one of these. With none it
// does not ask the database.
func ReadPullRequests[P any](
	ctx context.Context, s Store, these []PullRequest,
) ([]P, error) {
	numbers := map[string][]int{}
	for _, p := range these {
		numbers[p.Repository] = append(numbers[p.Repository], p.Number)
	}
	if len(numbers) == 0 {
		return nil, nil
	}
	var pullRequests []P
	err := s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		var texts []string
		query := tx.NewSelect().Model((*pullRequestRow)(nil)).
			Column("pull_request")
		// One condition for a repository: SQLite limits how many there are.
		for _, repository := range slices.Sorted(maps.Keys(numbers)) {
			query = query.WhereOr("repository = ? and number in (?)",
				repository, bun.List(numbers[repository]))
		}
		err := query.Scan(ctx, &texts)
		var broken error
		pullRequests, broken = decoded[P](texts)
		return errors.Join(err, broken)
	})
	return pullRequests, err
}

// keptPullRequests are the statements that keep an answer on pull requests. A
// row that would stay the same is left alone.
func keptPullRequests(pullRequests []PullRequest) []statement {
	statements := make([]statement, 0, len(pullRequests))
	for _, p := range pullRequests {
		row := pullRequestRow{
			Repository: p.Repository, Number: p.Number,
			Closed: p.Closed, PullRequest: document{p.Answer},
		}
		statements = append(statements, does(queries.NewInsert().Model(&row).
			On("CONFLICT (repository, number) DO UPDATE").
			Where("pull_request_row.closed <> excluded.closed "+
				"or pull_request_row.pull_request <> excluded.pull_request")))
	}
	return statements
}
