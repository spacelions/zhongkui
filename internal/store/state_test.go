package store

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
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
		Linear: Look{
			Service: started, Following: following, Asked: started,
			Answered: started, Failure: "no", Redirected: true, Until: started,
		},
		GitHub: Look{Service: started, Seen: map[string]string{"a": "b"}},
	}
	err := s.Follow(ctx, "o/r", following)
	for _, write := range []func() error{
		func() error { return s.Started(ctx, want.Service) },
		func() error { return s.KeepLook(ctx, Linear, want.Linear) },
		func() error { return s.KeepLook(ctx, GitHub, want.GitHub) },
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

// TestRowsOfAnEarlierZK checks that the rows that zk wrote before it had a
// service are read, and name no service.
func TestRowsOfAnEarlierZK(t *testing.T) {
	s := opened(t, t.TempDir())
	_, err := s.db.ExecContext(t.Context(), `insert into state values
		('linear', '{"answered":"2026-01-02T03:04:05Z"}')`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadState(t.Context(), s)
	want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err != nil || !got.Linear.Answered.Equal(want) ||
		!got.Linear.Service.IsZero() || !got.GitHub.Answered.IsZero() {
		t.Error(got, err)
	}
}

// TestBrokenState checks that a row of the state that cannot be decoded is an
// error.
func TestBrokenState(t *testing.T) {
	for _, name := range []string{serviceRow, Linear, GitHub} {
		s := opened(t, t.TempDir())
		_, err := s.db.ExecContext(t.Context(),
			`insert into state values (?, 'not JSON')`, name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ReadState(t.Context(), s); err == nil {
			t.Error("read a broken row", name)
		}
	}
}

// TestSameRowsStay checks that an answer writes a row only when it changes it.
func TestSameRowsStay(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	issue := Issue{
		ID: "a", Identifier: "SPA-1", Project: "p", Answer: "one",
	}
	pull := PullRequest{Repository: "o/r", Number: 1, Answer: "one"}
	keep := func() int {
		t.Helper()
		err := s.KeepLook(ctx, Linear, Look{},
			IssueAnswer([]Issue{issue}),
			PullRequestAnswer([]PullRequest{pull}))
		// The count is that of the one connection, since it was opened.
		var changes int
		if err == nil {
			err = s.db.QueryRowContext(ctx,
				"select total_changes()").Scan(&changes)
		}
		if err != nil {
			t.Fatal(err)
		}
		return changes
	}
	before := keep()
	var written []int
	for _, change := range []func(){
		func() {},
		func() { issue.Identifier = "SPA-2" },
		func() { issue.Project = "q" },
		func() { issue.Closed = "done" },
		func() { issue.Answer = "two" },
		func() { pull.Closed = "merged" },
		func() { pull.Answer = "two" },
		func() { pull.Repository = "O/R" },
	} {
		change()
		after := keep()
		written = append(written, after-before)
		before = after
	}
	// Each time the look's own row is written, and the row that changed.
	want := []int{1, 2, 2, 2, 2, 2, 2, 1}
	if !slices.Equal(written, want) {
		t.Error(written)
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
