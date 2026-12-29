// Package storage keeps GitHub's writes, in GitHub's words: the tables
// pull_requests and github_polls and GitHub's rows of changes, through the
// store's writes and reads; the store runs the tables' upgrades.
package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/github/internal/changes"
	"github.com/spacelions/zhongkui/internal/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/github/internal/response"
	"github.com/spacelions/zhongkui/internal/store"
)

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

// Keep returns the writes that keep these pull requests, the changes in
// them that the poll that began at asked noticed, the marks of what was seen
// and what was kept of each repository's main branch. With an error,
// nothing of them is to be kept.
func Keep(
	pullRequests []response.GitHubPullRequest, changed []changes.Change,
	asked time.Time, seen map[string]string,
	branches map[string]mainbranch.Summary,
) ([]store.Write, error) {
	writes, failed := keptPullRequests(pullRequests)
	rows, err := pollRows(seen, branches)
	return append(writes, store.ChangeWrite(changeRows(changed, asked)),
		store.Does(store.Queries().NewInsert().Model(&rows).
			On("CONFLICT (name) DO UPDATE").Set("value = excluded.value")),
	), errors.Join(failed, err)
}

// changeRows returns the changes of pull requests as the store takes them.
func changeRows(
	changed []changes.Change, noticed time.Time,
) []store.Change {
	rows := make([]store.Change, 0, len(changed))
	for _, c := range changed {
		rows = append(rows, store.Change{
			Service: store.GitHub, Item: c.Item, Kind: c.Kind,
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

// Seen returns, inside db, the marks of what the last poll saw.
func Seen(ctx context.Context, db bun.IDB) (map[string]string, error) {
	var seen map[string]string
	if err := decodedRow(ctx, db, seenRow, &seen); err != nil {
		return nil, fmt.Errorf("reading the stored marks: %w", err)
	}
	return seen, nil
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

// MainBranches returns, inside db, what was kept of each repository's main
// branch, by lower-case owner/name.
func MainBranches(
	ctx context.Context, db bun.IDB,
) (map[string]mainbranch.Summary, error) {
	var branches map[string]mainbranch.Summary
	if err := decodedRow(ctx, db, branchesRow, &branches); err != nil {
		return nil, fmt.Errorf("reading the stored main branches: %w", err)
	}
	return branches, nil
}
