// Package sqlite implements package tracker's persistence guarantees against
// zk's issues and changes tables through internal/store. Only cmd/zk/main.go
// wires this store into callers. Its tests prove, against the real table
// schema:
//
//   - Open, All and ByID match project and id exactly, letter case included,
//     even on columns that ignore it, because each query states collate
//     binary; Open keeps only rows whose closed is empty; all three return nil
//     without querying when given no projects or no IDs;
//   - Save keeps issue rows and change rows atomically in one transaction,
//     and leaves an issue row that did not change untouched;
//   - Save refuses a zero-value Issue and a blank service tag;
//   - reading a row whose JSON is corrupt, has an unsupported format, or holds
//     another ID fails closed with an error that names the row's id and
//     identifier and contains "a stored JSON text";
//   - the issues_require_domain_format trigger refuses writes of valid JSON
//     that omits format, as an older zk still running would write it.
package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
	"github.com/spacelions/zhongkui/internal/tracker"
)

// Store persists vendor-neutral tracker issues in table issues and writes
// change entries through internal/store.ChangeWrite. Use New; the zero value
// can do nothing.
type Store struct {
	store   store.Store
	service string
}

// New returns a Store backed by s that tags change rows with service.
func New(s store.Store, service string) Store {
	return Store{store: s, service: service}
}

// issueRow maps table issues privately. Its name gives the alias issue_row,
// referenced by the conflict predicate that leaves unchanged rows alone.
type issueRow struct {
	bun.BaseModel `bun:"table:issues"`

	ID         string `bun:",pk"`
	Identifier string
	Project    string
	Closed     string
	Issue      string
}

// Open returns open issues matching projects (exact, case-sensitive), ordered
// by ID. It returns nil without querying when projects is empty.
func (s Store) Open(ctx context.Context, projects []string) ([]tracker.Issue, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	return s.query(ctx, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Where("closed = ''").Where("project collate binary in (?)", bun.List(projects))
	})
}

// All returns all issues matching projects (exact, case-sensitive), open or
// closed, ordered by ID. It returns nil without querying when projects is empty.
func (s Store) All(ctx context.Context, projects []string) ([]tracker.Issue, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	return s.query(ctx, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Where("project collate binary in (?)", bun.List(projects))
	})
}

// ByID returns all issues matching ids (exact, case-sensitive), open or
// closed, ordered by ID. It returns nil without querying when ids is empty.
func (s Store) ByID(ctx context.Context, ids []string) ([]tracker.Issue, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return s.query(ctx, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Where("id collate binary in (?)", bun.List(ids))
	})
}

// Save stores issues and changes atomically in one transaction, leaving
// unchanged issue rows untouched. It rejects zero-value issues and a blank
// service name.
func (s Store) Save(
	ctx context.Context, issues []tracker.Issue,
	changed []tracker.Change, asked time.Time,
) error {
	if strings.TrimSpace(s.service) == "" {
		return errors.New("saving issues: blank service")
	}
	writes := make([]store.Write, 0, len(issues)+1)
	for _, iss := range issues {
		if iss.IsZero() {
			return fmt.Errorf("saving issues: %w", tracker.ErrIssue)
		}
		text, err := json.Marshal(encode(iss))
		if err != nil {
			return fmt.Errorf("saving issue %q (%q): %w", iss.ID(), iss.Identifier(), err)
		}
		row := issueRow{
			ID: iss.ID(), Identifier: iss.Identifier(),
			Project: iss.Project().ID, Closed: iss.Closed(), Issue: string(text),
		}
		writes = append(writes, tables.Does(tables.Queries().NewInsert().
			Model(&row).On("CONFLICT (id) DO UPDATE").
			Where("issue_row.identifier <> excluded.identifier "+
				"or issue_row.project <> excluded.project "+
				"or issue_row.closed <> excluded.closed "+
				"or issue_row.issue <> excluded.issue")))
	}
	return s.store.Keep(ctx, append(writes, store.ChangeWrite(changeRows(s.service, changed, asked)))...)
}

func (s Store) query(
	ctx context.Context, where func(*bun.SelectQuery) *bun.SelectQuery,
) ([]tracker.Issue, error) {
	var issues []tracker.Issue
	err := s.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var rows []issueRow
		sel := tables.DB(tx).NewSelect().Model((*issueRow)(nil)).
			Column("id", "identifier", "issue").Order("id")
		if err := where(sel).Scan(ctx, &rows); err != nil {
			return err
		}
		issues = make([]tracker.Issue, 0, len(rows))
		for _, r := range rows {
			iss, err := decode(r)
			if err != nil {
				return err
			}
			issues = append(issues, iss)
		}
		return nil
	})
	return issues, err
}

func changeRows(service string, changed []tracker.Change, noticed time.Time) []store.Change {
	rows := make([]store.Change, 0, len(changed))
	for _, c := range changed {
		rows = append(rows, store.Change{
			Service: service, Item: c.Item, Kind: c.Kind, Old: c.Old, New: c.New, Text: c.Text,
			Who: c.Who, ThroughProgram: c.ThroughProgram, Happened: c.Happened, Noticed: noticed, Link: c.Link,
		})
	}
	return rows
}
