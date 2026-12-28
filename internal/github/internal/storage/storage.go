// Package storage keeps GitHub's answers, in GitHub's words: the tables
// pull_requests and github_polls and GitHub's rows of changes, through the
// store's answers and reads; the store runs the tables' upgrades.
package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/github/internal/client"
	"github.com/spacelions/zhongkui/internal/store"
)

// The rows of the table github_polls.
const (
	seenRow = "seen"
	mainRow = "main"
)

// pollRow is a row of the table github_polls: what the GitHub part keeps of
// its last poll, as JSON.
type pollRow struct {
	bun.BaseModel `bun:"table:github_polls"`

	Name  string `bun:",pk"`
	Value string
}

// Keep returns the answers that keep these pull requests, the changes in
// them that the poll that began at asked noticed, the marks of what was seen
// and each repository's main metadata. With an error, nothing of them is to
// be kept.
func Keep(
	pullRequests []client.PullRequest, changes []client.Change,
	asked time.Time, seen map[string]string,
	main map[string]client.RepositoryMain,
) ([]store.Answer, error) {
	answers, failed := keptPullRequests(pullRequests)
	rows, err := pollRows(seen, main)
	return append(answers, store.ChangeAnswer(changeRows(changes, asked)),
		store.Does(store.Queries().NewInsert().Model(&rows).
			On("CONFLICT (name) DO UPDATE").Set("value = excluded.value")),
	), errors.Join(failed, err)
}

// changeRows returns the changes of pull requests as the store takes them.
func changeRows(
	changes []client.Change, noticed time.Time,
) []store.Change {
	rows := make([]store.Change, 0, len(changes))
	for _, c := range changes {
		rows = append(rows, store.Change{
			Service: store.GitHub, Item: c.Item, Kind: c.Kind,
			New: c.New, Text: c.Text, Who: c.Who,
			Happened: c.Happened, Noticed: noticed, Link: c.Link,
		})
	}
	return rows
}

// pollRows encodes the marks of what was seen and each repository's main
// metadata that has a known SHA. Both are written each time, so that a poll
// replaces the last one whole.
func pollRows(
	seen map[string]string, main map[string]client.RepositoryMain,
) ([]pollRow, error) {
	known := map[string]client.RepositoryMain{}
	for repo, m := range main {
		if m.SHA != "" {
			known[repo] = m
		}
	}
	seenText, seenErr := json.Marshal(seen)
	mainText, mainErr := json.Marshal(known)
	return []pollRow{
		{Name: seenRow, Value: string(seenText)},
		{Name: mainRow, Value: string(mainText)},
	}, errors.Join(seenErr, mainErr)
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

// Main returns, inside db, the kept main metadata of repo, and whether any
// is kept.
func Main(
	ctx context.Context, db bun.IDB, repo string,
) (client.RepositoryMain, bool, error) {
	var all map[string]json.RawMessage
	if err := decodedRow(ctx, db, mainRow, &all); err != nil {
		return client.RepositoryMain{}, false, fmt.Errorf(
			"decoding stored main metadata: %w", err,
		)
	}
	raw := all[strings.ToLower(repo)]
	if len(raw) == 0 {
		return client.RepositoryMain{}, false, nil
	}
	var main client.RepositoryMain
	if err := json.Unmarshal(raw, &main); err != nil {
		return client.RepositoryMain{}, false, fmt.Errorf(
			"decoding stored main metadata for %s: %w", repo, err,
		)
	}
	return main, true, nil
}
