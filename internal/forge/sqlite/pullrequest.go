package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
)

// pullRequestRow maps table pull_requests privately. Its name gives the alias
// pull_request_row used by the conflict predicate that skips unchanged rows.
type pullRequestRow struct {
	bun.BaseModel `bun:"table:pull_requests"`

	Repository  string `bun:",pk"`
	Number      int    `bun:",pk"`
	Closed      string
	PullRequest string
}

// Open returns the stored open pull requests of repositories (matching
// repository without regard to case) with required check outcomes evaluated
// against the stored main branches read in the same transaction.
func (s Store) Open(
	ctx context.Context, repositories []string,
) ([]forge.PullRequest, error) {
	if len(repositories) == 0 {
		return nil, nil
	}
	if err := checkRepositories(repositories); err != nil {
		return nil, err
	}
	var out []forge.PullRequest
	err := s.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		db := tables.DB(tx)
		kept, openErr := scanPullRequests(ctx, openQuery(db, repositories))
		branches, branchErr := decodeMainBranches(ctx, db)
		if err := errors.Join(openErr, branchErr); err != nil {
			return err
		}
		out = withRequiredChecks(kept, branches)
		return nil
	})
	return out, err
}

// One returns the stored pull request of repository (matching without regard
// to case) and number, open or closed, with required check outcomes evaluated
// against the stored main branches read in the same transaction.
func (s Store) One(
	ctx context.Context, repository string, number int,
) (forge.PullRequest, bool, error) {
	if err := checkRepositories([]string{repository}); err != nil {
		return forge.PullRequest{}, false, err
	}
	var out forge.PullRequest
	var found bool
	err := s.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		db := tables.DB(tx)
		kept, oneErr := scanPullRequests(ctx, selectPullRequests(db).
			Where("repository = ? collate nocase and number = ?", repository, number))
		branches, branchErr := decodeMainBranches(ctx, db)
		if err := errors.Join(oneErr, branchErr); err != nil {
			return err
		}
		if len(kept) > 0 {
			out, found = attachRequiredChecks(kept[0], branches), true
		}
		return nil
	})
	return out, found, err
}

// These returns the stored pull requests, open or closed, matching the
// repository (without regard to case) and number of each entry in
// pullRequests. With an empty slice it does not query the database.
func (s Store) These(
	ctx context.Context, pullRequests []forge.PullRequest,
) ([]forge.PullRequest, error) {
	numbers := map[string][]int{}
	for _, p := range pullRequests {
		repo := p.Repository()
		if err := checkRepositories([]string{repo}); err != nil {
			return nil, err
		}
		numbers[repo] = append(numbers[repo], p.Number())
	}
	if len(numbers) == 0 {
		return nil, nil
	}
	var kept []forge.PullRequest
	err := s.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		query := selectPullRequests(tables.DB(tx))
		// One condition per repository keeps SQLite's expression depth small.
		for _, repository := range slices.Sorted(maps.Keys(numbers)) {
			query = query.WhereOr(
				"repository = ? collate nocase and number in (?)",
				repository, bun.List(numbers[repository]),
			)
		}
		var err error
		kept, err = scanPullRequests(ctx, query)
		return err
	})
	return kept, err
}

// MainBranches returns what was stored of each repository's main branch.
func (s Store) MainBranches(
	ctx context.Context,
) (forge.MainBranches, error) {
	var branches forge.MainBranches
	err := s.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		branches, err = decodeMainBranches(ctx, tables.DB(tx))
		return err
	})
	return branches, err
}

func selectPullRequests(db bun.IDB) *bun.SelectQuery {
	return db.NewSelect().Model((*pullRequestRow)(nil)).
		Column("repository", "number", "pull_request")
}

func openQuery(db bun.IDB, repositories []string) *bun.SelectQuery {
	return selectPullRequests(db).Where("closed = ''").
		Where("repository collate nocase in (?)", bun.List(repositories))
}

func scanPullRequests(
	ctx context.Context, query *bun.SelectQuery,
) ([]forge.PullRequest, error) {
	var rows []pullRequestRow
	if err := query.Scan(ctx, &rows); err != nil {
		return nil, err
	}
	out := make([]forge.PullRequest, 0, len(rows))
	for _, row := range rows {
		p, err := decodePullRequest(row)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func withRequiredChecks(
	kept []forge.PullRequest, branches forge.MainBranches,
) []forge.PullRequest {
	out := make([]forge.PullRequest, len(kept))
	for i, p := range kept {
		out[i] = attachRequiredChecks(p, branches)
	}
	return out
}

func attachRequiredChecks(
	p forge.PullRequest, branches forge.MainBranches,
) forge.PullRequest {
	branch := branches.Of(p.Repository())
	return p.WithRequiredChecks(
		forge.EvaluateRequiredChecks(p, branch.RequiredChecks()),
	)
}

func pullRequestWrites(
	pullRequests []forge.PullRequest,
) ([]store.Write, error) {
	writes := make([]store.Write, 0, len(pullRequests))
	var failed error
	for _, p := range pullRequests {
		if p.IsZero() {
			failed = errors.Join(failed, fmt.Errorf(
				"saving pull requests: %w", forge.ErrPullRequest,
			))
			continue
		}
		text, err := json.Marshal(encodePullRequest(p))
		failed = errors.Join(failed, err)
		row := pullRequestRow{
			Repository: p.Repository(), Number: p.Number(),
			Closed: p.ClosedReason(), PullRequest: string(text),
		}
		writes = append(writes, tables.Does(tables.Queries().NewInsert().
			Model(&row).On("CONFLICT (repository, number) DO UPDATE").
			Where("pull_request_row.closed <> excluded.closed "+
				"or pull_request_row.pull_request <> excluded.pull_request")))
	}
	return writes, failed
}
