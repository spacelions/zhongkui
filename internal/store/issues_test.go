package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/uptrace/bun"
)

// The store keeps no table of issues itself: the Linear part does, through
// the store's openings. These test helpers play that part, with the table
// that the store's upgrades make.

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

// IssueWrite is the write that keeps these issues, through Does.
func IssueWrite(issues []Issue) Write {
	var write Write
	for _, i := range issues {
		row := issueRow{
			ID: i.ID, Identifier: i.Identifier, Project: i.Project,
			Closed: i.Closed, Issue: document{i.Answer},
		}
		write.statements = append(write.statements,
			Does(Queries().NewInsert().Model(&row).
				On("CONFLICT (id) DO UPDATE")).statements...)
	}
	return write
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

// allIssues reads the issues of projects, open or not, as a ProjectIssues
// does.
func allIssues[I any](
	ctx context.Context, db bun.IDB, projects []string,
) ([]I, error) {
	return issuesOf[I](ctx, db, projects, "")
}

// namedIssues reads the issues of projects with identifier, as a NamedIssues
// does.
func namedIssues[I any](
	ctx context.Context, db bun.IDB, projects []string, identifier string,
) ([]I, error) {
	return issuesOf[I](ctx, db, projects, "identifier = ?", identifier)
}

// reads are the reads of a pull request's snapshot that these tests make,
// with idOf finding the identifier.
func reads(idOf func(answer) string) PullRequestReads[answer, answer] {
	return PullRequestReads[answer, answer]{
		PullRequest: onePull[answer], IdentifierOf: idOf,
		Issues: namedIssues[answer],
	}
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
