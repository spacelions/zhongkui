package store

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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
		Linear: Poll{
			Service: started, Following: following, Asked: started,
			Answered: started, Failure: "no", Redirected: true, Until: started,
		},
		GitHub: Poll{
			Service:       started,
			FollowedSince: map[string]time.Time{"o/r": started},
		},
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
	err := s.Follow(ctx, "o/r", following)
	for _, write := range []func() error{
		func() error { return s.Started(ctx, want.Service) },
		func() error { return s.KeepPoll(ctx, Linear, want.Linear) },
		func() error { return s.KeepPoll(ctx, GitHub, want.GitHub) },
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

// TestPollRowOfMain checks that a GitHub poll row that main at aeaddc1
// wrote, with the keys seen and main that the GitHub part keeps elsewhere
// now, is read without them, and written again.
func TestPollRowOfMain(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	_, err := s.db.ExecContext(ctx, `insert into state values ('github',
		'{"service":"2026-01-02T03:04:05Z","following":null,`+
		`"asked":"2026-01-02T03:04:05Z","answered":"2026-01-02T03:04:05Z",`+
		`"failure":"","until":"0001-01-01T00:00:00Z",`+
		`"seen":{"PR_1":"m1"},"main":{"o/r":{"sha":"abc"}}}')`)
	answered := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	got, readErr := ReadState(ctx, s)
	if err != nil || readErr != nil || !got.GitHub.Answered.Equal(answered) {
		t.Fatal(got.GitHub, err, readErr)
	}
	if err := s.KeepPoll(ctx, GitHub, Poll{Failure: "down"}); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadState(ctx, s); err != nil ||
		got.GitHub.Failure != "down" {
		t.Error(got.GitHub, err)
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
	for _, name := range []string{serviceRow, Linear, GitHub, Reviews} {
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

// TestUnknownStateRowIgnored checks that a row in the state table whose name
// is not recognized is ignored without error.
func TestUnknownStateRowIgnored(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	_, err := s.db.ExecContext(ctx, `insert into state values
		('future', 'not JSON'),
		('linear', '{"answered":"2026-01-02T03:04:05Z"}')`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadState(ctx, s)
	want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err != nil || !got.Linear.Answered.Equal(want) {
		t.Error(got, err)
	}
}

// TestSameRowsStay checks that a write writes a row only when it changes it.
func TestSameRowsStay(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	pull := PullRequest{Repository: "o/r", Number: 1, Answer: "one"}
	keep := func() int {
		t.Helper()
		err := s.KeepPoll(ctx, GitHub, Poll{},
			PullRequestWrite([]PullRequest{pull}))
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
		func() { pull.Closed = "merged" },
		func() { pull.Answer = "two" },
		func() { pull.Repository = "O/R" },
	} {
		change()
		after := keep()
		written = append(written, after-before)
		before = after
	}
	// Each time the poll's own row is written, and the row that changed.
	want := []int{1, 2, 2, 1}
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

// TestKeepPollPreservesLaterUntil checks that a stored server wait deadline
// later than a new poll is preserved, and cleared once Asked passes it.
func TestKeepPollPreservesLaterUntil(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	later := t0.Add(30 * time.Minute)
	if err := s.KeepPoll(ctx, GitHub, Poll{Until: later}); err != nil {
		t.Fatal(err)
	}
	// Zero Asked (for example, follow-list update) keeps later Until.
	if err := s.KeepPoll(ctx, GitHub, Poll{Failure: "wait"}); err != nil {
		t.Fatal(err)
	}
	got, err := ReadState(ctx, s)
	if err != nil || !got.GitHub.Until.Equal(later) {
		t.Fatalf("zero Asked dropped Until: %v, %v", got.GitHub, err)
	}
	// Earlier Asked with shorter Until still keeps later Until.
	err = s.KeepPoll(ctx, GitHub, Poll{
		Asked: t0.Add(10 * time.Minute), Until: t0.Add(20 * time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err = ReadState(ctx, s)
	if err != nil || !got.GitHub.Until.Equal(later) {
		t.Fatalf("earlier Asked dropped Until: %v, %v", got.GitHub, err)
	}
	// Asked at or after stored Until lets a fresh poll clear Until.
	err = s.KeepPoll(ctx, GitHub, Poll{Asked: later, Answered: later})
	if err != nil {
		t.Fatal(err)
	}
	got, err = ReadState(ctx, s)
	if err != nil || !got.GitHub.Until.IsZero() {
		t.Fatalf("expired Until stayed: %v, %v", got.GitHub, err)
	}
}

// TestKeepPollErrors checks BeginTx, corrupt row read, exec and commit errors.
func TestKeepPollErrors(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.KeepPoll(canceled, GitHub, Poll{}); err == nil {
		t.Error("expected BeginTx error on canceled context")
	}
	if _, err := s.db.ExecContext(ctx,
		`insert into state values ('github', 'not JSON')`); err != nil {
		t.Fatal(err)
	}
	if err := s.KeepPoll(ctx, GitHub, Poll{}); err == nil {
		t.Error("expected corrupt existing poll error")
	}
	s2 := opened(t, t.TempDir())
	err := s2.KeepPoll(ctx, GitHub, Poll{}, IssueWrite([]Issue{{}}))
	if err == nil {
		t.Error("expected exec error on empty issue ID")
	}
	s3 := opened(t, t.TempDir())
	cctx, ccancel := context.WithCancel(ctx)
	s3.db = s3.db.WithQueryHook(before{"COMMIT", func() {
		ccancel()
		conn, cerr := s3.db.Conn(t.Context())
		if cerr == nil {
			cerr = conn.Close()
		}
		if cerr != nil {
			t.Error(cerr)
		}
	}})
	wantCancelled(t, s3, s3.KeepPoll(cctx, GitHub, Poll{}))
}
