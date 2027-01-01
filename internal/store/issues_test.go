package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/schema"

	"github.com/spacelions/zhongkui/internal/store/tables"
)

// The store keeps no table of issues itself: tracker's storage adapter,
// internal/tracker/sqlite, does. These test helpers play that part, with the
// table that the store's upgrades make.

type issueRow struct {
	bun.BaseModel `bun:"table:issues"`

	ID         string `bun:",pk"`
	Identifier string
	Project    string
	Closed     string
	Issue      document
}

// Issue is an issue as a test keeps it.
type Issue struct {
	ID         string
	Identifier string
	Project    string
	Closed     string
	Answer     any
}

// IssueWrite is the write that keeps these issues, built with tables.
func IssueWrite(issues []Issue) Write {
	statements := make([]schema.QueryAppender, 0, len(issues))
	for _, i := range issues {
		row := issueRow{
			ID: i.ID, Identifier: i.Identifier, Project: i.Project,
			Closed: i.Closed, Issue: document{formatAnswer(i.Answer)},
		}
		statements = append(statements, tables.Queries().NewInsert().
			Model(&row).On("CONFLICT (id) DO UPDATE"))
	}
	return tables.Does(statements...)
}

func formatAnswer(v any) any {
	if v == nil {
		return map[string]any{"format": 1}
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return v
	}
	obj["format"] = 1
	return obj
}

// issuesOf reads the issues of projects that where takes, by ID.
func issuesOf[I any](
	ctx context.Context, db bun.IDB, projects []string, where string,
	args ...any,
) ([]I, error) {
	var texts []string
	query := db.NewSelect().Model((*issueRow)(nil)).Column("issue").
		Where("project in (?)", bun.List(projects)).Order("id")
	if where != "" {
		query = query.Where(where, args...)
	}
	err := query.Scan(ctx, &texts)
	issues, broken := decoded[I](texts)
	return issues, errors.Join(err, broken)
}

// openIssues reads the open issues of projects, as a ProjectIssues does.
func openIssues[I any](
	ctx context.Context, db bun.IDB, projects []string,
) ([]I, error) {
	return issuesOf[I](ctx, db, projects, "closed = ''")
}

// decoded returns the values that texts hold, one JSON text each.
func decoded[T any](texts []string) ([]T, error) {
	var values []T
	list := "[" + strings.Join(texts, ",") + "]"
	err := json.Unmarshal([]byte(list), &values)
	if err != nil {
		err = fmt.Errorf("a stored JSON text: %w", err)
	}
	return values, err
}
