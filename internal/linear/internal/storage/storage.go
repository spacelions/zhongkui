// Package storage keeps Linear's data, in Linear's words: the table issues
// and Linear's rows of changes, in reads and writes of the store that it is
// handed; the store runs the table's upgrades.
package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/linear/internal/client"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
)

// issueRow is a row of the table issues. Its name gives the alias issue_row,
// which the write that leaves a row alone names.
type issueRow struct {
	bun.BaseModel `bun:"table:issues"`

	ID         string `bun:",pk"`
	Identifier string
	Project    string
	Closed     string
	Issue      string
}

// selected is the query for stored issues, by ID.
func selected(db bun.IDB) *bun.SelectQuery {
	return db.NewSelect().Model((*issueRow)(nil)).Column("issue").Order("id")
}

// scanned runs, in one read of s, the query that where makes of the query for
// stored issues, and decodes the issues that it finds.
func scanned(
	ctx context.Context, s store.Store,
	where func(*bun.SelectQuery) *bun.SelectQuery,
) ([]client.Issue, error) {
	var issues []client.Issue
	err := s.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var texts []string
		err := where(selected(tables.DB(tx))).Scan(ctx, &texts)
		var broken error
		issues, broken = decoded(texts)
		return errors.Join(err, broken)
	})
	return issues, err
}

// Open returns the stored open issues of the projects with these IDs,
// followed or not.
func Open(
	ctx context.Context, s store.Store, projects []string,
) ([]client.Issue, error) {
	return scanned(ctx, s, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Where("closed = ''").Where("project in (?)", bun.List(projects))
	})
}

// These returns the stored issues with these IDs, open or not. With none it
// does not ask the database.
func These(
	ctx context.Context, s store.Store, ids []string,
) ([]client.Issue, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return scanned(ctx, s, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Where("id in (?)", bun.List(ids))
	})
}

// All returns the stored issues of these projects, open or not.
func All(
	ctx context.Context, s store.Store, projects []string,
) ([]client.Issue, error) {
	return scanned(ctx, s, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Where("project in (?)", bun.List(projects))
	})
}

// Keep keeps, in one write of s, these issues, each whole as Linear
// answered, and the changes in them that the poll that began at asked
// noticed. A row that would stay the same is left alone, since all open
// issues come every few minutes. With an error, nothing is kept.
func Keep(
	ctx context.Context, s store.Store, issues []client.Issue,
	changes []client.Change, asked time.Time,
) error {
	writes := make([]store.Write, 0, len(issues)+1)
	var failed error
	for _, i := range issues {
		text, err := json.Marshal(i)
		failed = errors.Join(failed, err)
		row := issueRow{
			ID: i.ID, Identifier: i.Identifier, Project: i.Project.ID,
			Closed: i.Closed(), Issue: string(text),
		}
		writes = append(writes, tables.Does(tables.Queries().NewInsert().
			Model(&row).On("CONFLICT (id) DO UPDATE").
			Where("issue_row.identifier <> excluded.identifier "+
				"or issue_row.project <> excluded.project "+
				"or issue_row.closed <> excluded.closed "+
				"or issue_row.issue <> excluded.issue")))
	}
	if failed != nil {
		return failed
	}
	return s.Keep(ctx,
		append(writes, store.ChangeWrite(changeRows(changes, asked)))...)
}

// changeRows returns the changes of issues as the store takes them.
func changeRows(changes []client.Change, noticed time.Time) []store.Change {
	rows := make([]store.Change, 0, len(changes))
	for _, c := range changes {
		rows = append(rows, store.Change{
			Service: store.Linear, Item: c.Item,
			Kind: c.Kind, Old: c.Old, New: c.New, Text: c.Text,
			Who: c.Who, ThroughProgram: c.ThroughProgram,
			Happened: c.Happened, Noticed: noticed, Link: c.Link,
		})
	}
	return rows
}

// decoded decodes stored issues.
func decoded(texts []string) ([]client.Issue, error) {
	issues := make([]client.Issue, 0, len(texts))
	for _, text := range texts {
		var i client.Issue
		if err := json.Unmarshal([]byte(text), &i); err != nil {
			return nil, fmt.Errorf("a stored JSON text: %w", err)
		}
		issues = append(issues, i)
	}
	return issues, nil
}
