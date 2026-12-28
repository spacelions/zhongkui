package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/github/internal/client"
	"github.com/spacelions/zhongkui/internal/store"
)

// pullRequestRow is a row of the table pull_requests.
type pullRequestRow struct {
	bun.BaseModel `bun:"table:pull_requests"`

	Repository  string `bun:",pk"`
	Number      int    `bun:",pk"`
	Closed      string
	PullRequest string
}

// openPullRequests is the query for the stored pull requests that are open.
func openPullRequests(db bun.IDB) *bun.SelectQuery {
	return db.NewSelect().Model((*pullRequestRow)(nil)).Column("pull_request").
		Where("closed = ''")
}

// Open returns, inside db, the stored open pull requests of the repositories
// with these names, whatever their case, followed or not.
func Open(
	ctx context.Context, db bun.IDB, repositories []string,
) ([]client.PullRequest, error) {
	var texts []string
	err := openPullRequests(db).
		Where("repository in (?)", bun.List(repositories)).
		Scan(ctx, &texts)
	pullRequests, broken := decoded(texts)
	return pullRequests, errors.Join(err, broken)
}

// One returns, inside db, the stored pull request of repository and number,
// open or not, and whether it is stored.
func One(
	ctx context.Context, db bun.IDB, repository string, number int,
) (client.PullRequest, bool, error) {
	var texts []string
	err := db.NewSelect().Model((*pullRequestRow)(nil)).
		Column("pull_request").
		Where("repository = ? and number = ?", repository, number).
		Scan(ctx, &texts)
	if err != nil || len(texts) == 0 {
		return client.PullRequest{}, false, err
	}
	pullRequests, err := decoded(texts)
	if err != nil {
		return client.PullRequest{}, false, err
	}
	return pullRequests[0], true, nil
}

// These returns, inside db, the stored pull requests, open or not, that have
// the repository, whatever its case, and the number of one of these. With
// none it does not ask the database.
func These(
	ctx context.Context, db bun.IDB, these []client.PullRequest,
) ([]client.PullRequest, error) {
	numbers := map[string][]int{}
	for _, p := range these {
		name := p.Repository.NameWithOwner
		numbers[name] = append(numbers[name], p.Number)
	}
	if len(numbers) == 0 {
		return nil, nil
	}
	var texts []string
	query := db.NewSelect().Model((*pullRequestRow)(nil)).
		Column("pull_request")
	// One condition for a repository: SQLite limits how many there are.
	for _, repository := range slices.Sorted(maps.Keys(numbers)) {
		query = query.WhereOr("repository = ? and number in (?)",
			repository, bun.List(numbers[repository]))
	}
	err := query.Scan(ctx, &texts)
	pullRequests, broken := decoded(texts)
	return pullRequests, errors.Join(err, broken)
}

// keptPullRequests are the answers that keep pull requests, each whole, as
// GitHub answered. A row that would stay the same is left alone.
func keptPullRequests(
	pullRequests []client.PullRequest,
) ([]store.Answer, error) {
	answers := make([]store.Answer, 0, len(pullRequests))
	var failed error
	for _, p := range pullRequests {
		text, err := json.Marshal(p)
		failed = errors.Join(failed, err)
		row := pullRequestRow{
			Repository: p.Repository.NameWithOwner, Number: p.Number,
			Closed: p.Closed(), PullRequest: string(text),
		}
		answers = append(answers, store.Does(store.Queries().NewInsert().
			Model(&row).On("CONFLICT (repository, number) DO UPDATE").
			Where("pull_request_row.closed <> excluded.closed "+
				"or pull_request_row.pull_request <> excluded.pull_request")))
	}
	return answers, failed
}

// decoded decodes stored pull requests.
func decoded(texts []string) ([]client.PullRequest, error) {
	pullRequests := make([]client.PullRequest, 0, len(texts))
	for _, text := range texts {
		var p client.PullRequest
		if err := json.Unmarshal([]byte(text), &p); err != nil {
			return nil, fmt.Errorf("a stored JSON text: %w", err)
		}
		pullRequests = append(pullRequests, p)
	}
	return pullRequests, nil
}
