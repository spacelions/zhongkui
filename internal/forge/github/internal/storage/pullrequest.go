package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/forge/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/pullrequest"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
)

// pullRequestRow is a row of the table pull_requests.
type pullRequestRow struct {
	bun.BaseModel `bun:"table:pull_requests"`

	Repository  string `bun:",pk"`
	Number      int    `bun:",pk"`
	Closed      string
	PullRequest string
}

// selected is the query for stored pull requests.
func selected(db bun.IDB) *bun.SelectQuery {
	return db.NewSelect().Model((*pullRequestRow)(nil)).Column("pull_request")
}

// scanned runs query and decodes the pull requests that it finds.
func scanned(
	ctx context.Context, query *bun.SelectQuery,
) ([]response.GitHubPullRequest, error) {
	var texts []string
	err := query.Scan(ctx, &texts)
	pullRequests, broken := decoded(texts)
	return pullRequests, errors.Join(err, broken)
}

// openQuery is the query for the stored open pull requests of the repositories
// with these names, whatever their case.
func openQuery(db bun.IDB, repositories []string) *bun.SelectQuery {
	return selected(db).Where("closed = ''").
		Where("repository in (?)", bun.List(repositories))
}

// Open returns the stored open pull requests of the repositories with these
// names, whatever their case, followed or not, and what was kept of each
// repository's main branch, in one read of s.
func Open(
	ctx context.Context, s store.Store, repositories []string,
) (
	open []response.GitHubPullRequest,
	branches map[string]mainbranch.Summary, err error,
) {
	err = s.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		db := tables.DB(tx)
		var openErr error
		open, openErr = scanned(ctx, openQuery(db, repositories))
		return errors.Join(openErr, mainBranches(ctx, db, &branches))
	})
	return open, branches, err
}

// One returns the stored pull request of repository and number, open or not,
// whether it is stored, and what was kept of each repository's main branch,
// in one read of s.
func One(
	ctx context.Context, s store.Store, repository string, number int,
) (
	one response.GitHubPullRequest, found bool,
	branches map[string]mainbranch.Summary, err error,
) {
	err = s.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		db := tables.DB(tx)
		kept, oneErr := scanned(ctx, selected(db).
			Where("repository = ? and number = ?", repository, number))
		if len(kept) > 0 {
			one, found = kept[0], true
		}
		return errors.Join(oneErr, mainBranches(ctx, db, &branches))
	})
	return one, found, branches, err
}

// These returns the stored pull requests, open or not, that have the
// repository, whatever its case, and the number of one of these. With none it
// does not ask the database.
func These(
	ctx context.Context, s store.Store, these []response.GitHubPullRequest,
) ([]response.GitHubPullRequest, error) {
	numbers := map[string][]int{}
	for _, p := range these {
		name := p.Repository.NameWithOwner
		numbers[name] = append(numbers[name], p.Number)
	}
	if len(numbers) == 0 {
		return nil, nil
	}
	var kept []response.GitHubPullRequest
	err := s.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		query := selected(tables.DB(tx))
		// One condition for a repository: SQLite limits how many there are.
		for _, repository := range slices.Sorted(maps.Keys(numbers)) {
			query = query.WhereOr("repository = ? and number in (?)",
				repository, bun.List(numbers[repository]))
		}
		var err error
		kept, err = scanned(ctx, query)
		return err
	})
	return kept, err
}

// keptPullRequests are the writes that keep pull requests, each whole, as
// GitHub returned them. A row that would stay the same is left alone.
func keptPullRequests(
	pullRequests []response.GitHubPullRequest,
) ([]store.Write, error) {
	writes := make([]store.Write, 0, len(pullRequests))
	var failed error
	for _, p := range pullRequests {
		text, err := json.Marshal(p)
		failed = errors.Join(failed, err)
		row := pullRequestRow{
			Repository: p.Repository.NameWithOwner, Number: p.Number,
			Closed: pullrequest.Closed(p), PullRequest: string(text),
		}
		writes = append(writes, tables.Does(tables.Queries().NewInsert().
			Model(&row).On("CONFLICT (repository, number) DO UPDATE").
			Where("pull_request_row.closed <> excluded.closed "+
				"or pull_request_row.pull_request <> excluded.pull_request")))
	}
	return writes, failed
}

// decoded decodes stored pull requests.
func decoded(texts []string) ([]response.GitHubPullRequest, error) {
	pullRequests := make([]response.GitHubPullRequest, 0, len(texts))
	for _, text := range texts {
		var p response.GitHubPullRequest
		if err := json.Unmarshal([]byte(text), &p); err != nil {
			return nil, fmt.Errorf("a stored JSON text: %w", err)
		}
		pullRequests = append(pullRequests, p)
	}
	return pullRequests, nil
}
