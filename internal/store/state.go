package store

import (
	"context"
	"errors"
	"time"

	"github.com/uptrace/bun"
)

// The names of the rows of the table state.
const (
	serviceRow = "service"
	// Linear names the last look at Linear, and GitHub the one at GitHub.
	Linear = "linear"
	GitHub = "github"
)

// stateRow is a row of the table state.
type stateRow struct {
	bun.BaseModel `bun:"table:state"`

	Name  string `bun:",pk"`
	Value document
}

// Service is the service that runs, or that ran last.
type Service struct {
	PID     int       `json:"pid"`
	Version string    `json:"version"`
	Started time.Time `json:"started"`
}

// Look is the last look at one outside service.
type Look struct {
	// Service is when the service that looked started.
	Service time.Time `json:"service"`
	// Following is what zk followed then.
	Following []Followed `json:"following"`
	// Asked is when the look began, or zero when one is due, and Answered
	// when the outside service last answered.
	Asked    time.Time `json:"asked"`
	Answered time.Time `json:"answered"`
	// Failure is why it gave no answer, or "", and Redirected whether that is
	// a redirect, which zk does not follow.
	Failure    string `json:"failure"`
	Redirected bool   `json:"redirected,omitempty"`
	// Until is when it may be asked again, when it said how long to wait.
	Until time.Time `json:"until"`
	// Seen is the caller's mark of each thing that it has seen, by its ID.
	Seen map[string]string `json:"seen,omitempty"`
	// FollowedSince is the caller's time from which it writes down the changes
	// of each thing that it follows, by the thing's key.
	FollowedSince map[string]time.Time `json:"followedSince,omitempty"`
}

// State is what zk follows and how its service stands.
type State struct {
	// Following is all that zk follows, in the order of the repositories.
	Following []Followed
	Service   Service
	// Linear is the last look at Linear, about issues, and GitHub the one at
	// GitHub, about pull requests.
	Linear Look
	GitHub Look
}

// ReadState returns the state, read at one moment.
func ReadState(ctx context.Context, s Store) (State, error) {
	var state State
	err := s.reading(ctx, state.read)
	return state, err
}

// read reads the state inside tx.
func (v *State) read(ctx context.Context, tx bun.Tx) error {
	err := tx.NewSelect().Model(&v.Following).
		Order("repository", "name", "project").Scan(ctx)
	return errors.Join(err,
		readRow(ctx, tx, serviceRow, &v.Service),
		readRow(ctx, tx, Linear, &v.Linear),
		readRow(ctx, tx, GitHub, &v.GitHub))
}

// readRow reads into value what the row name of the table state holds, and
// leaves it as it is when there is no such row.
func readRow[T any](
	ctx context.Context, tx bun.Tx, name string, value *T,
) error {
	var texts []string
	err := tx.NewSelect().Model((*stateRow)(nil)).Column("value").
		Where("name = ?", name).Scan(ctx, &texts)
	values, broken := decoded[T](texts)
	for _, v := range values {
		*value = v
	}
	return errors.Join(err, broken)
}

// rowStatement is the statement that makes value the row name of the table
// state.
func rowStatement(name string, value any) statement {
	return does(queries.NewInsert().Replace().
		Model(&stateRow{Name: name, Value: document{value}}))
}

// Started writes down that service runs.
func (s Store) Started(ctx context.Context, service Service) error {
	return s.write(ctx, rowStatement(serviceRow, service))
}

// KeepLook writes the last look at the outside service that name names, Linear
// or GitHub, and in the same transaction what it answered.
func (s Store) KeepLook(
	ctx context.Context, name string, look Look, answers ...Answer,
) error {
	var statements []statement
	for _, a := range answers {
		statements = append(statements, a.statements...)
	}
	return s.write(ctx, append(statements, rowStatement(name, look))...)
}
