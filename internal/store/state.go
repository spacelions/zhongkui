package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
)

// The names of the rows of the table state.
const (
	serviceRow = "service"
	// Linear names the last look at Linear, GitHub the one at GitHub, and
	// Reviews the persisted pull request review decisions.
	Linear  = "linear"
	GitHub  = "github"
	Reviews = "reviews"
)

// stateRow is a row of the table state.
type stateRow struct {
	bun.BaseModel `bun:"table:state"`

	Name  string `bun:",pk"`
	Value document
}

// stateText is a row of the table state, with its JSON value kept as text.
type stateText struct {
	bun.BaseModel `bun:"table:state"`

	Name  string
	Value string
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
	// Main holds each followed repository's main metadata as JSON, keyed by
	// lower-case owner/name.
	Main map[string]json.RawMessage `json:"main,omitempty"`
}

// ReviewAction is one persisted review step action for a pull request.
type ReviewAction struct {
	Kind   string    `json:"kind"`
	Step   string    `json:"step"`
	Reason string    `json:"reason,omitempty"`
	Due    time.Time `json:"due,omitzero"`
}

// ReviewDecision is the stored review decision for one open pull request.
type ReviewDecision struct {
	HeadSHA       string               `json:"headSha,omitempty"`
	Criteria      string               `json:"criteria"`
	HasInput      bool                 `json:"hasInput,omitempty"`
	Path          string               `json:"path,omitempty"`
	Vendor        string               `json:"vendor,omitempty"`
	Skipped       bool                 `json:"skipped,omitempty"`
	WaitReason    string               `json:"waitReason,omitempty"`
	WaitDue       time.Time            `json:"waitDue,omitzero"`
	PrimaryRound  int                  `json:"primaryRound,omitempty"`
	SecurityRound int                  `json:"securityRound,omitempty"`
	Actions       []ReviewAction       `json:"actions,omitempty"`
	WaitSince     map[string]time.Time `json:"waitSince,omitempty"`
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
	// Reviews holds persisted review decisions by lower-case owner/name#number.
	Reviews map[string]ReviewDecision
}

// PullRequestSnapshot holds the consistent state, pull request row and linked
// issue rows read together in one read-only transaction.
type PullRequestSnapshot[I, P any] struct {
	State       State
	PullRequest P
	Found       bool
	Issues      []I
}

// ReadState returns the state, read at one moment.
func ReadState(ctx context.Context, s Store) (State, error) {
	var state State
	err := s.reading(ctx, state.read)
	return state, err
}

// ReadPullRequestSnapshot reads State, the stored pull request (open or not)
// for repository and number, and any stored issues in followed projects whose
// identifier matches identifierOf(pullRequest), all in one read transaction.
func ReadPullRequestSnapshot[I, P any](
	ctx context.Context, s Store, repository string, number int,
	identifierOf func(P) string,
) (PullRequestSnapshot[I, P], error) {
	var snap PullRequestSnapshot[I, P]
	err := s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		if err := snap.State.read(ctx, tx); err != nil {
			return err
		}
		return readSnapshotPullRequest(
			ctx, tx, repository, number, identifierOf, &snap,
		)
	})
	return snap, err
}

func readSnapshotPullRequest[I, P any](
	ctx context.Context, tx bun.Tx, repository string, number int,
	identifierOf func(P) string, snap *PullRequestSnapshot[I, P],
) error {
	var texts []string
	err := tx.NewSelect().Model((*pullRequestRow)(nil)).
		Column("pull_request").
		Where("repository = ? and number = ?", repository, number).
		Scan(ctx, &texts)
	if err != nil || len(texts) == 0 {
		return err
	}
	pulls, err := decoded[P](texts)
	if err != nil {
		return err
	}
	snap.Found, snap.PullRequest = true, pulls[0]
	var id string
	if identifierOf != nil {
		id = identifierOf(snap.PullRequest)
	}
	if id == "" {
		return nil
	}
	var issueTexts []string
	err = tx.NewSelect().Model((*issueRow)(nil)).Column("issue").
		Where("identifier = ?", id).
		Where("project in (?)", followedProjects(tx)).
		Order("id").
		Scan(ctx, &issueTexts)
	var broken error
	snap.Issues, broken = decoded[I](issueTexts)
	return errors.Join(err, broken)
}

// read reads the state inside tx.
func (v *State) read(ctx context.Context, tx bun.Tx) error {
	err := tx.NewSelect().Model(&v.Following).
		Order("repository", "name", "project").Scan(ctx)
	var rows []stateText
	err = errors.Join(err, tx.NewSelect().Model(&rows).Scan(ctx))
	for _, row := range rows {
		switch row.Name {
		case serviceRow:
			err = errors.Join(err, decodeRow(row.Value, &v.Service))
		case Linear:
			err = errors.Join(err, decodeRow(row.Value, &v.Linear))
		case GitHub:
			err = errors.Join(err, decodeRow(row.Value, &v.GitHub))
		case Reviews:
			err = errors.Join(err, decodeRow(row.Value, &v.Reviews))
		}
	}
	return err
}

// decodeRow decodes one stored JSON text into value.
func decodeRow(text string, value any) error {
	if err := json.Unmarshal([]byte(text), value); err != nil {
		return fmt.Errorf("a stored JSON text: %w", err)
	}
	return nil
}

// readRow reads into value what the row name of the table state holds, and
// leaves it as it is when there is no such row.
func readRow(ctx context.Context, tx bun.Tx, name string, value any) error {
	var texts []string
	err := tx.NewSelect().Model((*stateRow)(nil)).Column("value").
		Where("name = ?", name).Scan(ctx, &texts)
	for _, text := range texts {
		err = errors.Join(err, decodeRow(text, value))
	}
	return err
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

// KeepReviews writes the stored pull request review decisions, deleting the
// row when none remain.
func (s Store) KeepReviews(
	ctx context.Context, reviews map[string]ReviewDecision,
) error {
	if len(reviews) == 0 {
		return s.write(ctx, does(queries.NewDelete().Model((*stateRow)(nil)).
			Where("name = ?", Reviews)))
	}
	return s.write(ctx, rowStatement(Reviews, reviews))
}

// KeepLook writes the last look at the outside service that name names, Linear
// or GitHub, and in the same transaction what it answered. A stored server
// wait deadline that is still later than the look is preserved.
func (s Store) KeepLook(
	ctx context.Context, name string, look Look, answers ...Answer,
) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.failed(err)
	}
	if err := keepLookInTx(ctx, tx, name, look, answers); err != nil {
		return s.failed(ended(ctx, errors.Join(err, tx.Rollback())))
	}
	if err := tx.Commit(); err != nil {
		return s.failed(ended(ctx, err))
	}
	return nil
}

func keepLookInTx(
	ctx context.Context, tx bun.Tx, name string, look Look, answers []Answer,
) error {
	var current Look
	if err := readRow(ctx, tx, name, &current); err != nil {
		return err
	}
	if current.Until.After(look.Until) &&
		(look.Asked.IsZero() || current.Until.After(look.Asked)) {
		look.Until = current.Until
	}
	var statements []statement
	for _, a := range answers {
		statements = append(statements, a.statements...)
	}
	for _, c := range append(statements, rowStatement(name, look)) {
		if _, err := tx.ExecContext(ctx, c.text, c.args...); err != nil {
			return err
		}
	}
	return nil
}
