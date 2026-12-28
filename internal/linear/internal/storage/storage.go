// Package storage keeps Linear's writes, in Linear's words: the table issues
// and Linear's rows of changes, through the store's writes and reads; the
// store runs the table's upgrades.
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

// scanned runs query and decodes the issues that it finds.
func scanned(
	ctx context.Context, query *bun.SelectQuery,
) ([]client.Issue, error) {
	var texts []string
	err := query.Scan(ctx, &texts)
	issues, broken := decoded(texts)
	return issues, errors.Join(err, broken)
}

// Open returns, inside db, the stored open issues of the projects with these
// IDs, followed or not.
func Open(
	ctx context.Context, db bun.IDB, projects []string,
) ([]client.Issue, error) {
	return scanned(ctx, selected(db).Where("closed = ''").
		Where("project in (?)", bun.List(projects)))
}

// These returns, inside db, the stored issues with these IDs, open or not.
// With none it does not ask the database.
func These(
	ctx context.Context, db bun.IDB, ids []string,
) ([]client.Issue, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return scanned(ctx, selected(db).Where("id in (?)", bun.List(ids)))
}

// All returns, inside db, the stored issues of these projects, open or not.
func All(
	ctx context.Context, db bun.IDB, projects []string,
) ([]client.Issue, error) {
	return scanned(ctx, selected(db).
		Where("project in (?)", bun.List(projects)))
}

// Named returns, inside db, the stored issues of these projects, open or not,
// whose identifier is identifier, whatever its case.
func Named(
	ctx context.Context, db bun.IDB, projects []string, identifier string,
) ([]client.Issue, error) {
	return scanned(ctx, selected(db).Where("identifier = ?", identifier).
		Where("project in (?)", bun.List(projects)))
}

// Keep returns the writes that keep these issues, each whole as Linear
// answered, and the changes in them that the poll that began at asked
// noticed. A row that would stay the same is left alone, since all open
// issues come every few minutes. With an error, nothing of them is to be
// kept.
func Keep(
	issues []client.Issue, changes []client.Change, asked time.Time,
) ([]store.Write, error) {
	writes := make([]store.Write, 0, len(issues)+1)
	var failed error
	for _, i := range issues {
		text, err := json.Marshal(i)
		failed = errors.Join(failed, err)
		row := issueRow{
			ID: i.ID, Identifier: i.Identifier, Project: i.Project.ID,
			Closed: i.Closed(), Issue: string(text),
		}
		writes = append(writes, store.Does(store.Queries().NewInsert().
			Model(&row).On("CONFLICT (id) DO UPDATE").
			Where("issue_row.identifier <> excluded.identifier "+
				"or issue_row.project <> excluded.project "+
				"or issue_row.closed <> excluded.closed "+
				"or issue_row.issue <> excluded.issue")))
	}
	return append(writes, store.ChangeWrite(changeRows(changes, asked))),
		failed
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
