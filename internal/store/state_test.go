package store

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestStateComesBack checks that the review decisions that are kept are read
// again.
func TestStateComesBack(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	started := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	want := State{
		Reviews: map[string]ReviewDecision{
			"o/r#1": {
				HeadSHA: "abc", Criteria: "## Acceptance criteria\n- AC1",
				HasInput: true, Path: "full", Vendor: "gemini",
				PrimaryRound: 1, SecurityRound: 1,
				Actions: []ReviewAction{{
					Kind: "start", Step: "review", Due: started,
				}},
				WaitSince: map[string]time.Time{"review": started},
			},
		},
	}
	err := s.KeepReviews(ctx, want.Reviews)
	got, readErr := ReadState(ctx, s)
	if err != nil || readErr != nil || !reflect.DeepEqual(got, want) {
		t.Error(got, err, readErr)
	}
}

// TestBrokenState checks that a row of the review decisions that cannot be
// decoded is an error.
func TestBrokenState(t *testing.T) {
	for _, name := range []string{Reviews} {
		s := opened(t, t.TempDir())
		_, err := s.db.ExecContext(t.Context(),
			`insert into state values (?, 'not JSON')`, name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ReadState(t.Context(), s); err == nil ||
			!strings.Contains(err.Error(), "a stored JSON text") {
			t.Error("read a broken row", name, err)
		}
	}
}

// TestUnknownStateRowIgnored checks that a row in the state table that is
// not the store's own, such as one that poll keeps, the service's record that
// daemon keeps, or one that a later zk writes, is ignored without error, even
// when it cannot be decoded, while the review decisions are read.
func TestUnknownStateRowIgnored(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	_, err := s.db.ExecContext(ctx, `insert into state values
		('future', 'not JSON'), ('linear', 'not JSON'),
		('service', 'not JSON'), ('reviews', '{"o/r#1":{"criteria":"c"}}')`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadState(ctx, s)
	if err != nil || len(got.Reviews) != 1 ||
		got.Reviews["o/r#1"].Criteria != "c" {
		t.Error(got, err)
	}
}

// TestOneConnection checks that the database has one connection, and that it is
// in WAL mode.
func TestOneConnection(t *testing.T) {
	s := opened(t, t.TempDir())
	var mode string
	err := s.db.QueryRowContext(t.Context(), "pragma journal_mode").Scan(&mode)
	if n := s.db.Stats().MaxOpenConnections; n != 1 || mode != "wal" {
		t.Error(n, mode, err)
	}
}

// TestKeepReviewsDelete checks that empty review maps remove the reviews row.
func TestKeepReviewsDelete(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	err := s.KeepReviews(ctx, map[string]ReviewDecision{
		"o/r#1": {HeadSHA: "abc", HasInput: true},
	})
	if err == nil {
		err = s.KeepReviews(ctx, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	state, err := ReadState(ctx, s)
	if err != nil || state.Reviews != nil {
		t.Error(state.Reviews, err)
	}
}
