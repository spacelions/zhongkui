package store

import (
	"context"
	"errors"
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
		err := s.KeepPoll(ctx, Linear, Poll{},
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
	// Each time the poll's own row is written, and the row that changed.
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
	err := s2.KeepPoll(ctx, GitHub, Poll{}, IssueAnswer([]Issue{{}}))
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

// TestReadPullRequestSnapshot checks consistent snapshot reads for missing,
// open, closed, linked, unlinked, case-insensitive, unfollowed, multi-repo
// shared project, ambiguous and corrupt pull request rows.
func TestReadPullRequestSnapshot(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	following := []Followed{
		{Repository: "o/r", Project: "p1", Name: "one"},
		{Repository: "o/r", Project: "p2", Name: "two"},
	}
	pull1 := answer{Title: "spa-1"}
	pull2 := answer{Title: "SPA-2"}
	pullClosed := answer{Title: "SPA-3"}
	pullMissing := answer{Title: "SPA-404"}
	pullUnfollowed := answer{Title: "SPA-9"}
	pullEmpty := answer{Title: ""}
	i1 := answer{Title: "Issue 1"}
	i2a, i2b := answer{Title: "Issue 2a"}, answer{Title: "Issue 2b"}
	iClosed := answer{Title: "Issue 3 closed"}
	iUnfollowed := answer{Title: "Issue 9 unfollowed"}
	err := errors.Join(
		s.Follow(ctx, "o/r", following),
		s.Follow(ctx, "o/r2", []Followed{
			{Repository: "o/r2", Project: "p1", Name: "one"},
		}),
		s.KeepPoll(ctx, Linear, Poll{}, IssueAnswer([]Issue{
			{ID: "a1", Identifier: "SPA-1", Project: "p1", Answer: i1},
			{ID: "a2", Identifier: "SPA-2", Project: "p1", Answer: i2a},
			{ID: "a3", Identifier: "SPA-2", Project: "p2", Answer: i2b},
			{
				ID: "a4", Identifier: "SPA-3", Project: "p1",
				Closed: "finished", Answer: iClosed,
			},
			{ID: "a5", Identifier: "SPA-9", Project: "p9", Answer: iUnfollowed},
		})),
		s.KeepPoll(ctx, GitHub, Poll{}, PullRequestAnswer([]PullRequest{
			{Repository: "o/r", Number: 1, Answer: pull1},
			{Repository: "o/r", Number: 2, Answer: pull2},
			{Repository: "o/r", Number: 3, Closed: "merged", Answer: pullClosed},
			{Repository: "o/r", Number: 4, Answer: pullMissing},
			{Repository: "o/r", Number: 5, Answer: pullUnfollowed},
			{Repository: "o/r", Number: 6, Answer: pullEmpty},
		})),
	)
	if err != nil {
		t.Fatal(err)
	}
	idOf := func(a answer) string { return a.Title }
	miss, err := ReadPullRequestSnapshot[answer, answer](
		ctx, s, "o/r", 9, onePull[answer], idOf,
	)
	if err != nil || miss.Found || len(miss.State.Following) != 3 {
		t.Fatalf("missing snapshot = %+v, %v", miss, err)
	}
	snap1, err := ReadPullRequestSnapshot[answer, answer](
		ctx, s, "O/R", 1, onePull[answer], idOf,
	)
	if err != nil || !snap1.Found ||
		snap1.PullRequest != pull1 || !slices.Equal(snap1.Issues, []answer{i1}) {
		t.Fatalf("snap1 = %+v, %v", snap1, err)
	}
	snap2, err := ReadPullRequestSnapshot[answer, answer](
		ctx, s, "o/r", 2, onePull[answer], idOf,
	)
	if err != nil || !slices.Equal(snap2.Issues, []answer{i2a, i2b}) {
		t.Fatalf("snap2 = %+v, %v", snap2, err)
	}
	snapClosed, err := ReadPullRequestSnapshot[answer, answer](
		ctx, s, "o/r", 3, onePull[answer], idOf,
	)
	if err != nil || !snapClosed.Found ||
		!slices.Equal(snapClosed.Issues, []answer{iClosed}) {
		t.Fatalf("snapClosed = %+v, %v", snapClosed, err)
	}
	for _, num := range []int{4, 5, 6} {
		snap, err := ReadPullRequestSnapshot[answer, answer](
			ctx, s, "o/r", num, onePull[answer], idOf,
		)
		if err != nil || !snap.Found || len(snap.Issues) != 0 {
			t.Fatalf("snap %d = %+v, %v", num, snap, err)
		}
	}
	snapNil, err := ReadPullRequestSnapshot[answer, answer](
		ctx, s, "o/r", 3, onePull[answer], nil,
	)
	if err != nil || !snapNil.Found || snapNil.PullRequest != pullClosed ||
		snapNil.Issues != nil {
		t.Fatalf("snapNil = %+v, %v", snapNil, err)
	}
	checkSnapshotErrors(t, idOf)
}

func checkSnapshotErrors(t *testing.T, idOf func(answer) string) {
	t.Helper()
	ctx := t.Context()
	// Corrupt state row.
	s1 := opened(t, t.TempDir())
	if _, err := s1.db.ExecContext(ctx,
		`insert into state values ('linear', 'bad')`); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPullRequestSnapshot[answer, answer](
		ctx, s1, "o/r", 1, onePull[answer], idOf,
	); err == nil || !strings.Contains(err.Error(), "a stored JSON text") {
		t.Errorf("corrupt state = %v", err)
	}
	// Corrupt pull_request JSON.
	s2 := opened(t, t.TempDir())
	if _, err := s2.db.ExecContext(ctx,
		`insert into pull_requests values ('o/r', 1, '', 'bad')`); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPullRequestSnapshot[answer, answer](
		ctx, s2, "o/r", 1, onePull[answer], idOf,
	); err == nil || !strings.Contains(err.Error(), "a stored JSON text") {
		t.Errorf("corrupt pull request = %v", err)
	}
	// Corrupt linked issue JSON.
	s3 := opened(t, t.TempDir())
	err := errors.Join(
		s3.Follow(ctx, "o/r", []Followed{
			{Repository: "o/r", Project: "p1", Name: "one"},
		}),
		s3.KeepPoll(ctx, GitHub, Poll{}, PullRequestAnswer([]PullRequest{
			{Repository: "o/r", Number: 1, Answer: answer{Title: "SPA-1"}},
		})),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s3.db.ExecContext(ctx,
		`insert into issues values ('bad', 'SPA-1', 'p1', '', 'bad')`,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPullRequestSnapshot[answer, answer](
		ctx, s3, "o/r", 1, onePull[answer], idOf,
	); err == nil || !strings.Contains(err.Error(), "a stored JSON text") {
		t.Errorf("corrupt issue = %v", err)
	}
	// Dropped pull_requests table.
	s4 := opened(t, t.TempDir())
	if _, err := s4.db.ExecContext(ctx, `drop table pull_requests`); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPullRequestSnapshot[answer, answer](
		ctx, s4, "o/r", 1, onePull[answer], idOf,
	); err == nil {
		t.Error("expected error after dropping pull_requests")
	}
}
