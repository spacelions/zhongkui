// Package sqlite implements package forge's persistence guarantees against
// zk's pull_requests, forge_polls, and changes tables through internal/store.
// Only cmd/zk/main.go wires this adapter into callers.
package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
)

const (
	seenRow     = "seen"
	branchesRow = "main_branches"
)

// Store persists vendor-neutral pull requests, poll metadata, and change rows
// through internal/store. Use New; the zero value does nothing.
type Store struct {
	store   store.Store
	service string
}

// New returns a Store backed by s that tags change rows with changeService.
func New(s store.Store, changeService string) Store {
	return Store{store: s, service: changeService}
}

// pollRow maps table forge_polls privately.
type pollRow struct {
	bun.BaseModel `bun:"table:forge_polls"`

	Name  string `bun:",pk"`
	Value string
}

// Known returns the stored open pull requests of repositories (matching
// repository without regard to case) and the opaque change-detection marks
// from forge_polls, in one read transaction.
func (s Store) Known(
	ctx context.Context, repositories []string,
) (open []forge.PullRequest, seen map[string]string, err error) {
	if err := checkRepositories(repositories); err != nil {
		return nil, nil, err
	}
	err = s.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		db := tables.DB(tx)
		var openErr error
		if len(repositories) > 0 {
			open, openErr = scanPullRequests(ctx, openQuery(db, repositories))
		}
		return errors.Join(openErr, decodeMarks(ctx, db, &seen))
	})
	return open, seen, err
}

// KeepPoll writes changed pull_requests rows, forge change rows through
// store.ChangeWrite, and forge_polls rows whole in one atomic transaction.
// It fails closed on a blank service name, a zero-value PullRequest, or an
// invalid PullRequest.
func (s Store) KeepPoll(
	ctx context.Context, snapshot forge.PollSnapshot,
	changed []forge.Change, asked time.Time,
) error {
	if strings.TrimSpace(s.service) == "" {
		return errors.New("saving pull requests: blank service")
	}
	writes, failed := pullRequestWrites(snapshot.PullRequests)
	rows, err := encodePollRows(snapshot.Seen, snapshot.Main)
	if err = errors.Join(failed, err); err != nil {
		return err
	}
	return s.store.Keep(ctx, append(writes,
		store.ChangeWrite(changeRows(s.service, changed, asked)),
		tables.Does(tables.Queries().NewInsert().Model(&rows).
			On("CONFLICT (name) DO UPDATE").Set("value = excluded.value")),
	)...)
}

func checkRepositories(repositories []string) error {
	for _, repo := range repositories {
		if strings.ContainsRune(repo, 0) {
			return fmt.Errorf("%w: repository contains NUL byte", forge.ErrRepository)
		}
	}
	return nil
}

func changeRows(
	service string, changed []forge.Change, noticed time.Time,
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

func encodePollRows(
	seen map[string]string, branches map[string]forge.MainBranch,
) ([]pollRow, error) {
	nonZero := make(map[string]forge.MainBranch, len(branches))
	for repo, branch := range branches {
		if !branch.IsZero() {
			nonZero[repo] = branch
		}
	}
	validated, branchErr := forge.NewMainBranches(nonZero)
	known := map[string]mainBranchJSON{}
	for repo, branch := range validated {
		if branch.SHA != "" {
			known[repo] = encodeMainBranch(branch)
		}
	}
	seenText, seenErr := json.Marshal(seen)
	branchesText, branchesErr := json.Marshal(known)
	return []pollRow{
		{Name: seenRow, Value: string(seenText)},
		{Name: branchesRow, Value: string(branchesText)},
	}, errors.Join(branchErr, seenErr, branchesErr)
}

func decodeMarks(
	ctx context.Context, db bun.IDB, seen *map[string]string,
) error {
	return decodePollRow(ctx, db, seenRow, seen)
}

func decodeMainBranches(
	ctx context.Context, db bun.IDB,
) (forge.MainBranches, error) {
	text, found, err := readPollRow(ctx, db, branchesRow)
	if err != nil || !found {
		return nil, err
	}
	var raw map[string]mainBranchJSON
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return nil, fmt.Errorf(
			"stored forge_polls row %q: %w: %w",
			branchesRow, forge.ErrMainBranches, err,
		)
	}
	if len(raw) == 0 {
		return nil, nil
	}
	entries := make(map[string]forge.MainBranch, len(raw))
	for repo, dto := range raw {
		entries[repo] = decodeMainBranch(dto)
	}
	branches, err := forge.NewMainBranches(entries)
	if err != nil {
		return nil, fmt.Errorf(
			"stored forge_polls row %q: %w: %w",
			branchesRow, forge.ErrMainBranches, err,
		)
	}
	return branches, nil
}

type requiredCheckJSON struct {
	Name     string `json:"name"`
	SourceID int64  `json:"sourceId,omitempty"`
}

type mainBranchJSON struct {
	SHA            string              `json:"sha,omitempty"`
	Settings       forge.Settings      `json:"settings,omitempty"`
	SettingsText   string              `json:"settingsText,omitempty"`
	Rules          forge.Rules         `json:"rules,omitempty"`
	RequiredChecks []requiredCheckJSON `json:"requiredChecks,omitempty"`
}

func encodeMainBranch(b forge.MainBranch) mainBranchJSON {
	dto := mainBranchJSON{
		SHA: b.SHA, Settings: b.Settings, SettingsText: b.SettingsText,
		Rules: b.Rules,
	}
	for _, rc := range b.RequiredChecks {
		dto.RequiredChecks = append(dto.RequiredChecks, requiredCheckJSON(rc))
	}
	return dto
}

func decodeMainBranch(dto mainBranchJSON) forge.MainBranch {
	var required []forge.RequiredCheck
	for _, rc := range dto.RequiredChecks {
		required = append(required, forge.RequiredCheck(rc))
	}
	return forge.MainBranch{
		SHA: dto.SHA, Settings: dto.Settings, SettingsText: dto.SettingsText,
		Rules: dto.Rules, RequiredChecks: required,
	}
}

func readPollRow(
	ctx context.Context, db bun.IDB, name string,
) (string, bool, error) {
	var texts []string
	err := db.NewSelect().Model((*pollRow)(nil)).Column("value").
		Where("name = ?", name).Scan(ctx, &texts)
	if err != nil || len(texts) == 0 {
		return "", false, err
	}
	return texts[0], true, nil
}

func decodePollRow(ctx context.Context, db bun.IDB, name string, v any) error {
	text, found, err := readPollRow(ctx, db, name)
	if err != nil || !found {
		return err
	}
	if err := json.Unmarshal([]byte(text), v); err != nil {
		return fmt.Errorf("stored forge_polls row %q: %w", name, err)
	}
	return nil
}
