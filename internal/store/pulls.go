package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/uptrace/bun"
)

// pullRequestRow is a row of the table pull_requests.
type pullRequestRow struct {
	bun.BaseModel `bun:"table:pull_requests"`

	Repository string `bun:",pk"`
	Number     int    `bun:",pk"`
	Closed     string
	Pull       document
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

// StoredPullRequest is one stored pull request. P is the caller's type for
// it.
type StoredPullRequest[P any] struct {
	PullRequest P
	// Left says why it is not among the open ones of what zk follows: the
	// Closed that it was kept with, or else "not followed". It is "" for one
	// that is among them.
	Left string
}

// ReadList returns what ReadView does and, read at the same moment, the open
// pull requests of the followed repositories, in no set order. P is the
// caller's type for a pull request: what was kept as its Answer is decoded
// into it.
func ReadList[I, P any](
	ctx context.Context, s Store,
) (View[I], []P, error) {
	var view View[I]
	var pulls []P
	err := s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		var texts []string
		err := openPullRequests(tx).
			Where("repository in (?)", followedRepositories(tx)).
			Scan(ctx, &texts)
		var broken error
		pulls, broken = decoded[P](texts)
		return errors.Join(view.readOpen(ctx, tx), err, broken)
	})
	return view, pulls, err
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
	var pulls []P
	err := s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		var texts []string
		err := openPullRequests(tx).
			Where("repository in (?)", bun.List(repositories)).
			Scan(ctx, &texts)
		var broken error
		pulls, broken = decoded[P](texts)
		return errors.Join(err, broken)
	})
	return pulls, err
}

// ReadPullRequest returns the pull request with this number in repository,
// whatever the case, and what ReadView does but for the issues. repository is
// owner/name, or the name alone. A pull request that the database does not
// have is an error, and so is a name alone that fits several repositories
// with this number.
func ReadPullRequest[I, P any](
	ctx context.Context, s Store, repository string, number int,
) (View[I], StoredPullRequest[P], error) {
	var view View[I]
	var stored StoredPullRequest[P]
	named := "repository = ?"
	if !strings.Contains(repository, "/") {
		// substr drops the column's collation.
		named = "substr(repository, instr(repository, '/') + 1) " +
			"collate nocase = ?"
	}
	var rows []struct{ Repository, Pull, Gone string }
	err := s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		err := tx.NewSelect().Model((*pullRequestRow)(nil)).
			Column("repository", "pull").
			ColumnExpr("case when closed <> '' then closed "+
				"when repository in (?) then '' else 'not followed' end "+
				"as gone", followedRepositories(tx)).
			Where(named, repository).Where("number = ?", number).
			Order("repository").Scan(ctx, &rows)
		return errors.Join(view.readAlways(ctx, tx), err)
	})
	if err != nil {
		return view, stored, err
	}
	switch len(rows) {
	case 0:
		return view, stored, fmt.Errorf(
			"zk's database has no pull request %s#%d", repository, number,
		)
	case 1:
		stored.Left = rows[0].Gone
		err = json.Unmarshal([]byte(rows[0].Pull), &stored.PullRequest)
		if err != nil {
			err = s.failed(fmt.Errorf("a stored JSON text: %w", err))
		}
		return view, stored, err
	}
	long := make([]string, 0, len(rows))
	for _, r := range rows {
		long = append(long, fmt.Sprintf("%s#%d", r.Repository, number))
	}
	return view, stored, fmt.Errorf("%s#%d fits several pull requests: %s",
		repository, number, strings.Join(long, ", "))
}

// KeepPullRequests writes pull requests as a service answered them at the
// time at.
func (s Store) KeepPullRequests(
	ctx context.Context, pulls []PullRequest, at time.Time,
) error {
	return s.write(ctx, keptPullRequests(pulls, at)...)
}

// keptPullRequests are the changes that keep an answer on pull requests from
// the time at.
func keptPullRequests(pulls []PullRequest, at time.Time) []change {
	changes := []change{answeredChange("github", at)}
	for _, p := range pulls {
		row := pullRequestRow{
			Repository: p.Repository, Number: p.Number,
			Closed: p.Closed, Pull: document{p.Answer},
		}
		changes = append(changes,
			does(queries.NewInsert().Replace().Model(&row)))
	}
	return changes
}
