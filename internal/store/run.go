// This file reads and updates zk's review runs in SQLite. ReserveRun checks
// the latest stored state and inserts a new running row in one short
// transaction before any program starts. The update helpers save process
// details, state changes, and delivery retries.

package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
)

// The lifecycle states of a review run.
const (
	RunRunning   = "running"
	RunPosting   = "posting"
	RunCompleted = "completed"
	RunFailed    = "failed"
	RunCancelled = "cancelled"
)

// ErrRunState is returned when an update misses its row or expected state.
var ErrRunState = errors.New("run not found or no longer in expected state")

// Run is one attempted review run stored in the runs table.
type Run struct {
	ID                             string `bun:",pk"`
	Repository, Role, Vendor       string
	Model, HeadSHA, Criteria       string
	MainSHA, State, Reason         string
	Verdict, WorktreePath          string
	OutputPath, ProcStart          string
	Conversation, ResultJSON       string
	Marker, ReviewURL              string
	Number, Round, FormVersion     int
	PID, SessionID, PostAttempts   int
	StartedAt, DeadlineAt, EndedAt time.Time `bun:"-"`
	PostSentAt, NextPostAt         time.Time `bun:"-"`
}

type runRow struct {
	bun.BaseModel `bun:"table:runs"`
	Run
	StartedAt, DeadlineAt, EndedAt string
	PostSentAt, NextPostAt         string
}

// Snapshot is the store state read in an immediate reservation transaction.
type Snapshot[I, P any] struct {
	View[I]
	PullRequests []P
	Runs         []Run
}

// ProcessIdentity is the OS identity and time budget recorded before release.
type ProcessIdentity struct {
	PID, SessionID        int
	ProcStart             string
	StartedAt, DeadlineAt time.Time
}

// RunTransition moves a run from FromState to ToState.
type RunTransition struct {
	ID, FromState, ToState, Reason, Verdict, Conversation string
	EndedAt                                               time.Time
	ResultJSON, ReviewURL                                 string
}

// PostAttempt records a delivery attempt or retry schedule on a posting run.
type PostAttempt struct {
	ID, Reason              string
	Attempted, ClearPending bool
	SentAt, NextPostAt      time.Time
}

// ReadSnapshot reads following, state, all issues of followed projects (open
// or closed), open pull requests of followed repositories, and runs together.
func ReadSnapshot[I, P any](
	ctx context.Context, s Store, read OpenPullRequests[P],
) (Snapshot[I, P], error) {
	var snap Snapshot[I, P]
	err := s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		var rErr error
		snap, rErr = readSnapshot[I](ctx, tx, read)
		return rErr
	})
	return snap, err
}

// ReserveRun reads the full snapshot in one immediate transaction, calls
// decide, and when ok is true inserts the chosen run in state running.
func ReserveRun[I, P any](
	ctx context.Context, s Store, read OpenPullRequests[P],
	decide func(Snapshot[I, P]) (Run, bool, error),
) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, s.failed(err)
	}
	snap, err := readSnapshot[I](ctx, tx, read)
	if err != nil {
		return false, s.failed(ended(ctx, errors.Join(err, tx.Rollback())))
	}
	run, ok, err := decide(snap)
	if err != nil || !ok {
		return false, errors.Join(err, s.failedIf(ctx, tx.Rollback()))
	}
	if run.State != RunRunning {
		err = errors.New("reserved run must be in running state")
	} else {
		run.Criteria = noNUL(run.Criteria)
		run.Reason = noNUL(run.Reason)
		row := runRow{
			Run: run, StartedAt: stampNano(run.StartedAt),
			DeadlineAt: stampNano(run.DeadlineAt),
			EndedAt:    stampNano(run.EndedAt),
			PostSentAt: stampNano(run.PostSentAt),
			NextPostAt: stampNano(run.NextPostAt),
		}
		_, err = tx.NewInsert().Model(&row).Exec(ctx)
	}
	if err != nil {
		return false, s.failed(ended(ctx, errors.Join(err, tx.Rollback())))
	}
	err = s.failedIf(ctx, tx.Commit())
	return err == nil, err
}

func readSnapshot[I, P any](
	ctx context.Context, tx bun.Tx, read OpenPullRequests[P],
) (Snapshot[I, P], error) {
	var snap Snapshot[I, P]
	var issueTexts []string
	issueErr := tx.NewSelect().Model((*issueRow)(nil)).Column("issue").
		Where("project in (?)", followedProjects(tx)).
		Order("id").Scan(ctx, &issueTexts)
	issues, brokenIssues := decoded[I](issueTexts)
	names, pullErr := followedRepositories(ctx, tx)
	var pullRequests []P
	if pullErr == nil && len(names) > 0 {
		pullRequests, pullErr = read(ctx, tx, names)
	}
	runs, runsErr := selectRuns(ctx, tx, "")
	snap.Issues, snap.PullRequests, snap.Runs = issues, pullRequests, runs
	return snap, errors.Join(
		snap.read(ctx, tx), issueErr, brokenIssues, pullErr, runsErr,
	)
}

func (s Store) failedIf(ctx context.Context, err error) error {
	if err != nil {
		return s.failed(ended(ctx, err))
	}
	return nil
}

// ReadRuns returns all runs for repo (case-insensitive) and num.
func ReadRuns(ctx context.Context, s Store, r string, n int) ([]Run, error) {
	return s.readRuns(ctx, "repository = ? and number = ?", r, n)
}

// ReadUnfinishedRuns returns all runs in running or posting state.
func ReadUnfinishedRuns(ctx context.Context, s Store) ([]Run, error) {
	return s.readRuns(ctx, "state in ('running', 'posting')")
}

// ReadRun returns the run with id, and whether it exists.
func ReadRun(ctx context.Context, s Store, id string) (Run, bool, error) {
	runs, err := s.readRuns(ctx, "id = ?", id)
	if err != nil || len(runs) == 0 {
		return Run{}, false, err
	}
	return runs[0], true, nil
}

// RecordRunProcess persists process identity and deadline on a running row.
func (s Store) RecordRunProcess(
	ctx context.Context, id string, p ProcessIdentity,
) error {
	u := queries.NewUpdate().Model((*runRow)(nil)).Set(
		"pid = ?, proc_start = ?, session_id = ?, started_at = ?, "+
			"deadline_at = ?", p.PID, p.ProcStart, p.SessionID,
		stampNano(p.StartedAt), stampNano(p.DeadlineAt),
	).Where("id = ? and state = ?", id, RunRunning)
	return s.updateRun(ctx, does(u))
}

// TransitionRun moves a run from FromState (running or posting) to ToState.
func (s Store) TransitionRun(ctx context.Context, t RunTransition) error {
	if (t.FromState != RunRunning && t.FromState != RunPosting) ||
		t.ToState == t.FromState {
		return fmt.Errorf("transitioning run %q: %w", t.ID, ErrRunState)
	}
	u := queries.NewUpdate().Model((*runRow)(nil)).
		Set("state = ?, reason = ?", t.ToState, noNUL(t.Reason)).
		Where("id = ? and state = ?", t.ID, t.FromState)
	vals := [5]string{
		noNUL(t.Verdict), noNUL(t.Conversation), stampNano(t.EndedAt),
		noNUL(t.ResultJSON), noNUL(t.ReviewURL),
	}
	for i, col := range [5]string{
		"verdict", "conversation", "ended_at", "result_json", "review_url",
	} {
		if vals[i] != "" {
			u = u.Set(col+" = ?", vals[i])
		}
	}
	return s.updateRun(ctx, does(u))
}

// RecordPostAttempt updates delivery tracking on a posting run.
func (s Store) RecordPostAttempt(ctx context.Context, a PostAttempt) error {
	u := queries.NewUpdate().Model((*runRow)(nil)).
		Set("next_post_at = ?, reason = ?",
			stampNano(a.NextPostAt), noNUL(a.Reason)).
		Where("id = ? and state = ?", a.ID, RunPosting)
	if a.Attempted {
		u = u.Set("post_attempts = post_attempts + 1, post_sent_at = ?",
			stampNano(a.SentAt))
	} else if a.ClearPending {
		u = u.Set("post_sent_at = ''")
	}
	return s.updateRun(ctx, does(u))
}

func (s Store) readRuns(
	ctx context.Context, where string, args ...any,
) ([]Run, error) {
	var runs []Run
	return runs, s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		var err error
		runs, err = selectRuns(ctx, tx, where, args...)
		return err
	})
}

func (s Store) updateRun(ctx context.Context, update statement) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.failed(err)
	}
	res, err := tx.ExecContext(ctx, update.text, update.args...)
	if err == nil {
		if n, rErr := res.RowsAffected(); rErr != nil || n != 1 {
			err = cmp.Or(rErr, ErrRunState)
		}
	}
	if err != nil {
		return s.failed(ended(ctx, errors.Join(err, tx.Rollback())))
	}
	return s.failedIf(ctx, tx.Commit())
}

func selectRuns(
	ctx context.Context, tx bun.Tx, where string, args ...any,
) ([]Run, error) {
	var rows []runRow
	q := tx.NewSelect().Model(&rows).OrderExpr("rowid asc")
	if where != "" {
		q = q.Where(where, args...)
	}
	if err := q.Scan(ctx); err != nil {
		return nil, err
	}
	runs := make([]Run, len(rows))
	for i, row := range rows {
		r := row.Run
		dsts := [5]*time.Time{
			&r.StartedAt, &r.DeadlineAt, &r.EndedAt, &r.PostSentAt, &r.NextPostAt,
		}
		for j, text := range [5]string{
			row.StartedAt, row.DeadlineAt, row.EndedAt,
			row.PostSentAt, row.NextPostAt,
		} {
			if text != "" {
				t, err := time.Parse(time.RFC3339Nano, text)
				if err != nil {
					return nil, fmt.Errorf("a stored run timestamp: %w", err)
				}
				*dsts[j] = t
			}
		}
		runs[i] = r
	}
	return runs, nil
}

func stampNano(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}
