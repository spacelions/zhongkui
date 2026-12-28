package store

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/uptrace/bun"
)

// The store keeps no table of pull requests itself: the GitHub part does,
// through the store's openings. These test helpers play that part, with the
// table that the store's upgrades make.

type pullRequestRow struct {
	bun.BaseModel `bun:"table:pull_requests"`

	Repository  string `bun:",pk"`
	Number      int    `bun:",pk"`
	Closed      string
	PullRequest document
}

// PullRequest is a pull request as a test keeps it.
type PullRequest struct {
	Repository string
	Number     int
	Closed     string
	Answer     any
}

// PullRequestAnswer is an answer that keeps these pull requests, through Does.
func PullRequestAnswer(pullRequests []PullRequest) Answer {
	queries := make([]*bun.InsertQuery, 0, len(pullRequests))
	for _, p := range pullRequests {
		row := pullRequestRow{
			Repository: p.Repository, Number: p.Number,
			Closed: p.Closed, PullRequest: document{p.Answer},
		}
		queries = append(queries, Queries().NewInsert().Model(&row).
			On("CONFLICT (repository, number) DO UPDATE").
			Where("pull_request_row.closed <> excluded.closed "+
				"or pull_request_row.pull_request <> excluded.pull_request"))
	}
	var answer Answer
	for _, q := range queries {
		answer.statements = append(answer.statements,
			Does(q).statements...)
	}
	return answer
}

// openPulls reads the open pull requests of repositories, as an
// OpenPullRequests does.
func openPulls[P any](
	ctx context.Context, db bun.IDB, repositories []string,
) ([]P, error) {
	var texts []string
	err := db.NewSelect().Model((*pullRequestRow)(nil)).
		Column("pull_request").Where("closed = ''").
		Where("repository in (?)", bun.List(repositories)).Scan(ctx, &texts)
	pullRequests, broken := decoded[P](texts)
	return pullRequests, errors.Join(err, broken)
}

// onePull reads one pull request, as a OnePullRequest does.
func onePull[P any](
	ctx context.Context, db bun.IDB, repository string, number int,
) (P, bool, error) {
	var texts []string
	var zero P
	err := db.NewSelect().Model((*pullRequestRow)(nil)).
		Column("pull_request").
		Where("repository = ? and number = ?", repository, number).
		Scan(ctx, &texts)
	if err != nil || len(texts) == 0 {
		return zero, false, err
	}
	pullRequests, err := decoded[P](texts)
	if err != nil {
		return zero, false, err
	}
	return pullRequests[0], true, nil
}

// ReadPullRequests returns the stored pull requests of these, open or not.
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

// ReadOpenPullRequests returns the stored open pull requests of repositories.
func ReadOpenPullRequests[P any](
	ctx context.Context, s Store, repositories []string,
) ([]P, error) {
	var pullRequests []P
	err := s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		var err error
		pullRequests, err = openPulls[P](ctx, tx, repositories)
		return err
	})
	return pullRequests, err
}
