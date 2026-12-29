package store

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestStateComesBack checks that what the service writes is read again.
func TestStateComesBack(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	started := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	following := []Followed{{Repository: "o/r", Project: "p", Name: "one"}}
	want := State{
		Following: following,
		Service:   Service{PID: 7, Version: "v1", Started: started},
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
	// Nothing followed is no list at all, as a poll's record keeps it.
	if empty, err := ReadState(ctx, s); err != nil || empty.Following != nil {
		t.Error("nothing followed:", empty.Following, err)
	}
	err := s.Follow(ctx, "o/r", following)
	for _, write := range []func() error{
		func() error { return s.Started(ctx, want.Service) },
		func() error { return s.KeepReviews(ctx, want.Reviews) },
	} {
		if err == nil {
			err = write()
		}
	}
	got, readErr := ReadState(ctx, s)
	if err != nil || readErr != nil || !reflect.DeepEqual(got, want) {
		t.Error(got, err, readErr)
	}
}

// TestBrokenState checks that a row of the state that cannot be decoded is an
// error.
func TestBrokenState(t *testing.T) {
	for _, name := range []string{serviceRow, Reviews} {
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
// not the store's own, such as one that polling keeps or one that a later zk
// writes, is ignored without error.
func TestUnknownStateRowIgnored(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	_, err := s.db.ExecContext(ctx, `insert into state values
		('future', 'not JSON'), ('linear', 'not JSON'),
		('service', '{"pid":7}')`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadState(ctx, s)
	if err != nil || got.Service.PID != 7 {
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

// TestLockService checks the service's lock: who holds it, that a second
// process cannot take it, and that it goes with the process.
func TestLockService(t *testing.T) {
	home := t.TempDir()
	if pid, err := ServiceHolder(home); pid != 0 || err != nil {
		t.Fatal("before any zk ran:", pid, err)
	}
	opened(t, home)
	other := holder(t, folder(home), holdService)
	pid, err := ServiceHolder(home)
	if pid != other.Process.Pid || err != nil {
		t.Error("while another holds it:", pid, err)
	}
	_, err = LockService(home)
	if err == nil || err.Error() != "zk's background service runs already" {
		t.Error("a second service:", err)
	}
	if err := other.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	// Wait says that it was killed.
	if err := other.Wait(); err == nil {
		t.Fatal("the other process was not killed")
	}
	lock, err := LockService(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if pid, err := ServiceHolder(home); pid != 0 || err != nil {
		t.Error("once dropped:", pid, err)
	}
}

// TestLockUnusable checks that a lock file that cannot be opened is an error.
func TestLockUnusable(t *testing.T) {
	home := t.TempDir()
	if _, err := LockService(home); err == nil {
		t.Error("took a lock in no folder")
	}
	opened(t, home)
	if err := os.Mkdir(filepath.Join(folder(home), serviceLock),
		0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ServiceHolder(home); err == nil {
		t.Error("asked about a folder")
	}
	if _, err := LockService(home); err == nil {
		t.Error("locked a folder")
	}
}

// TestLogFile checks where the service's log is.
func TestLogFile(t *testing.T) {
	want := "/h/Library/Logs/zk/service.log"
	if got := LogFile("/h"); got != want {
		t.Error(got)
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
