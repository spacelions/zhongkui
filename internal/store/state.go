package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/store/tables"
)

// The names of the store's own rows of the table state. Other rows are kept
// by those who own them.
const (
	serviceRow = "service"
	// Reviews names the persisted pull request review decisions.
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

// State is how zk's background service stands, and the review decisions.
type State struct {
	Service Service
	// Reviews holds persisted review decisions by lower-case owner/name#number.
	Reviews map[string]ReviewDecision
}

// ReadState returns the state, read at one moment.
func ReadState(ctx context.Context, s Store) (State, error) {
	var state State
	err := s.reading(ctx, state.read)
	return state, err
}

// read reads the state inside tx.
func (v *State) read(ctx context.Context, tx bun.Tx) error {
	var rows []stateText
	err := tx.NewSelect().Model(&rows).Scan(ctx)
	for _, row := range rows {
		switch row.Name {
		case serviceRow:
			err = errors.Join(err, decodeRow(row.Value, &v.Service))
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

// rowWrite is the write that makes value the row name of the table state.
func rowWrite(name string, value any) Write {
	return tables.Does(tables.Queries().NewInsert().Replace().
		Model(&stateRow{Name: name, Value: document{value}}))
}

// Started writes down that service runs.
func (s Store) Started(ctx context.Context, service Service) error {
	return s.Keep(ctx, rowWrite(serviceRow, service))
}

// KeepReviews writes the stored pull request review decisions, deleting the
// row when none remain.
func (s Store) KeepReviews(
	ctx context.Context, reviews map[string]ReviewDecision,
) error {
	if len(reviews) == 0 {
		return s.Keep(ctx, tables.Does(tables.Queries().NewDelete().
			Model((*stateRow)(nil)).Where("name = ?", Reviews)))
	}
	return s.Keep(ctx, rowWrite(Reviews, reviews))
}
