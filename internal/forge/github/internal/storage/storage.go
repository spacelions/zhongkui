// Package storage keeps GitHub's data, in GitHub's words: the tables
// pull_requests and github_polls and GitHub's rows of changes, in reads and
// writes of the store that it is handed; the store runs the tables' upgrades.
package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/forge/github/internal/changes"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/client"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
)

// service names GitHub on the changes that this room keeps.
const service = "github"

// The rows of the table github_polls.
const (
	seenRow     = "seen"
	branchesRow = "main_branches"
)

// pollRow is a row of the table github_polls: what the GitHub part keeps of
// its last poll, as JSON.
type pollRow struct {
	bun.BaseModel `bun:"table:github_polls"`

	Name  string `bun:",pk"`
	Value string
}

// Keep keeps, in one write of s, the pull requests that result brings, the
// changes in them that the poll that began at asked noticed, the marks of
// what was seen and what was kept of each repository's main branch. With an
// error, nothing is kept.
func Keep(
	ctx context.Context, s store.Store, result client.Result,
	changed []changes.Change, asked time.Time,
) error {
	writes, failed := keptPullRequests(result.PullRequests)
	rows, err := pollRows(result.Seen, result.Main)
	if err = errors.Join(failed, err); err != nil {
		return err
	}
	return s.Keep(ctx, append(writes,
		store.ChangeWrite(changeRows(changed, asked)),
		tables.Does(tables.Queries().NewInsert().Model(&rows).
			On("CONFLICT (name) DO UPDATE").Set("value = excluded.value")),
	)...)
}

// changeRows returns the changes of pull requests as the store takes them.
func changeRows(
	changed []changes.Change, noticed time.Time,
) []store.Change {
	rows := make([]store.Change, 0, len(changed))
	for _, c := range changed {
		rows = append(rows, store.Change{
			Service: service, Item: c.Item, Kind: c.Kind,
			New: c.New, Text: c.Text, Who: c.Who,
			Happened: c.Happened, Noticed: noticed, Link: c.Link,
		})
	}
	return rows
}

// pollRows encodes the marks of what was seen and each repository's main
// branch that has a known SHA. Both are written each time, so that a poll
// replaces the last one whole.
func pollRows(
	seen map[string]string, branches map[string]mainbranch.Summary,
) ([]pollRow, error) {
	known := map[string]mainbranch.Summary{}
	for repo, m := range branches {
		if m.SHA != "" {
			known[repo] = m
		}
	}
	seenText, seenErr := json.Marshal(seen)
	branchesText, branchesErr := json.Marshal(known)
	return []pollRow{
		{Name: seenRow, Value: string(seenText)},
		{Name: branchesRow, Value: string(branchesText)},
	}, errors.Join(seenErr, branchesErr)
}

// Known returns the stored open pull requests of the repositories with these
// names, whatever their case, and the marks of what the last poll saw, in one
// read of s.
func Known(
	ctx context.Context, s store.Store, repositories []string,
) (open []response.GitHubPullRequest, seen map[string]string, err error) {
	err = s.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		db := tables.DB(tx)
		var openErr error
		open, openErr = scanned(ctx, openQuery(db, repositories))
		return errors.Join(openErr, marks(ctx, db, &seen))
	})
	return open, seen, err
}

// marks decodes, inside db, the marks of what the last poll saw into seen.
func marks(ctx context.Context, db bun.IDB, seen *map[string]string) error {
	if err := decodedRow(ctx, db, seenRow, seen); err != nil {
		return fmt.Errorf("reading the stored marks: %w", err)
	}
	return nil
}

// decodedRow decodes the row name of github_polls into v, leaving v as it is
// when there is none.
func decodedRow(ctx context.Context, db bun.IDB, name string, v any) error {
	var texts []string
	err := db.NewSelect().Model((*pollRow)(nil)).Column("value").
		Where("name = ?", name).Scan(ctx, &texts)
	if err != nil || len(texts) == 0 {
		return err
	}
	return json.Unmarshal([]byte(texts[0]), v)
}

// MainBranches returns what was kept of each repository's main branch, by
// owner/name.
func MainBranches(
	ctx context.Context, s store.Store,
) (map[string]mainbranch.Summary, error) {
	var branches map[string]mainbranch.Summary
	err := s.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		return mainBranches(ctx, tables.DB(tx), &branches)
	})
	return branches, err
}

// mainBranches decodes, inside db, what was kept of each repository's main
// branch into branches.
func mainBranches(
	ctx context.Context, db bun.IDB, branches *map[string]mainbranch.Summary,
) error {
	if err := decodedRow(ctx, db, branchesRow, branches); err != nil {
		return fmt.Errorf("reading the stored main branches: %w", err)
	}
	return nil
}
