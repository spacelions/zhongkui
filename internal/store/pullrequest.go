package store

import (
	"context"
	"errors"
	"time"

	"github.com/uptrace/bun"
)

// pullRequestRow is a row of the table pull_requests.
type pullRequestRow struct {
	bun.BaseModel `bun:"table:pull_requests"`

	Repository  string `bun:",pk"`
	Number      int    `bun:",pk"`
	Closed      string
	PullRequest document `bun:"pull"`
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

// ReadList returns what ReadView does and, read at the same moment, the open
// pull requests of the followed repositories, in no set order. P is the
// caller's type for a pull request: what was kept as its Answer is decoded
// into it.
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
	return tx.NewSelect().Model((*pullRequestRow)(nil)).Column("pull").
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

// KeepPullRequests writes pull requests as a service answered them at the
// time at.
func (s Store) KeepPullRequests(
	ctx context.Context, pullRequests []PullRequest, at time.Time,
) error {
	return s.write(ctx, keptPullRequests(pullRequests, at)...)
}

// keptPullRequests are the changes that keep an answer on pull requests from
// the time at.
func keptPullRequests(pullRequests []PullRequest, at time.Time) []change {
	changes := []change{answeredChange("github", at)}
	for _, p := range pullRequests {
		row := pullRequestRow{
			Repository: p.Repository, Number: p.Number,
			Closed: p.Closed, PullRequest: document{p.Answer},
		}
		changes = append(changes,
			does(queries.NewInsert().Replace().Model(&row)))
	}
	return changes
}
