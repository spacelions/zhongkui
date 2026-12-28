package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func sampleRun(id, marker string) Run {
	return Run{
		ID:           id,
		Repository:   "owner/repo",
		Number:       140,
		Role:         "review",
		Round:        1,
		Vendor:       "gemini",
		Model:        "gemini-4-neon-xhigh",
		HeadSHA:      "0123456789abcdef0123456789abcdef01234567",
		Criteria:     "AC1: must work",
		MainSHA:      "fedcba9876543210fedcba9876543210fedcba98",
		FormVersion:  1,
		State:        RunRunning,
		WorktreePath: "/tmp/runs/" + id + "/checkout",
		OutputPath:   "/tmp/logs/" + id,
		Marker:       marker,
	}
}

func reserveOne(t *testing.T, s Store, r Run) {
	t.Helper()
	ok, err := ReserveRun[answer, answer](t.Context(), s, allIssues[answer],
		openPulls[answer],
		func(Snapshot[answer, answer]) (Run, bool, error) {
			return r, true, nil
		})
	if err != nil || !ok {
		t.Fatalf("ReserveRun(%s): ok=%v err=%v", r.ID, ok, err)
	}
}

// TestRunsConstraintsAndIndexes checks STRICT schema CHECK constraints, unique
// marker, partial unique running index (posting occupies no live slot), and
// index use on repository + number.
func TestRunsConstraintsAndIndexes(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())

	badCases := map[string]func(*Run){
		"empty id":          func(r *Run) { r.ID = "" },
		"empty repository":  func(r *Run) { r.Repository = "" },
		"zero number":       func(r *Run) { r.Number = 0 },
		"empty role":        func(r *Run) { r.Role = "" },
		"zero round":        func(r *Run) { r.Round = 0 },
		"negative round":    func(r *Run) { r.Round = -2 },
		"negative version":  func(r *Run) { r.FormVersion = -1 },
		"empty marker":      func(r *Run) { r.Marker = "" },
		"negative pid":      func(r *Run) { r.PID = -1 },
		"negative session":  func(r *Run) { r.SessionID = -1 },
		"negative attempts": func(r *Run) { r.PostAttempts = -1 },
		"not running state": func(r *Run) { r.State = RunPosting },
	}
	for name, mutate := range badCases {
		r := sampleRun("bad-"+name, "m-"+name)
		mutate(&r)
		ok, err := ReserveRun[answer, answer](ctx, s, allIssues[answer],
			openPulls[answer],
			func(Snapshot[answer, answer]) (Run, bool, error) {
				return r, true, nil
			})
		if err == nil || ok {
			t.Errorf("%s: expected error, got ok=%v err=%v", name, ok, err)
		}
	}

	// Reserve two roles on the same pull request concurrently, including a
	// multi-word role name so store stays domain-agnostic.
	r1 := sampleRun("run-1", "marker-1")
	reserveOne(t, s, r1)
	sec := sampleRun("run-sec", "marker-sec")
	sec.Role = "security review"
	reserveOne(t, s, sec)

	// Duplicate running row for same pull request and role (different case)
	// must fail.
	dup := sampleRun("run-dup", "marker-dup")
	dup.Repository = "OWNER/REPO"
	ok, err := ReserveRun[answer, answer](ctx, s, allIssues[answer],
		openPulls[answer],
		func(Snapshot[answer, answer]) (Run, bool, error) {
			return dup, true, nil
		})
	if err == nil || ok {
		t.Fatalf("duplicate running slot succeeded: ok=%v err=%v", ok, err)
	}

	// Transition run-1 to posting: now a new running row for the same pull
	// request and role on a different input must succeed (posting occupies no
	// live slot).
	if err := s.TransitionRun(ctx, RunTransition{
		ID: "run-1", FromState: RunRunning, ToState: RunPosting,
	}); err != nil {
		t.Fatal(err)
	}
	// Reusing marker-1 must still fail via UNIQUE(marker).
	reuseMarker := sampleRun("run-2-bad", "marker-1")
	if ok, err := ReserveRun[answer, answer](ctx, s, allIssues[answer],
		openPulls[answer],
		func(Snapshot[answer, answer]) (Run, bool, error) {
			return reuseMarker, true, nil
		}); err == nil || ok {
		t.Fatalf("duplicate marker succeeded: ok=%v err=%v", ok, err)
	}
	// New marker with same pull request and role while old row is posting
	// must succeed.
	r2 := sampleRun("run-2", "marker-2")
	r2.Repository = "OWNER/REPO"
	r2.HeadSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	reserveOne(t, s, r2)

	// Direct invalid state CHECK constraint in SQLite.
	if _, err := s.db.ExecContext(ctx,
		`update runs set state = 'bogus' where id = 'run-2'`); err == nil {
		t.Error("invalid state bypassed CHECK constraint")
	}

	// Verify ReadRuns uses runs_pull_request index and case-insensitive match.
	runs, err := ReadRuns(ctx, s, "Owner/Repo", 140)
	if err != nil || len(runs) != 3 {
		t.Fatalf("ReadRuns: %d %v", len(runs), err)
	}
	if runs[0].ID != "run-1" || runs[1].ID != "run-sec" || runs[2].ID != "run-2" {
		t.Errorf("unexpected order: %q %q %q", runs[0].ID, runs[1].ID, runs[2].ID)
	}
	var id, parent, unused int
	var detail string
	err = s.db.DB.QueryRowContext(ctx,
		`explain query plan select * from runs
		where repository = ? and number = ?`, "owner/repo", 140,
	).Scan(&id, &parent, &unused, &detail)
	if err != nil || !strings.Contains(detail, "USING INDEX runs_pull_request") {
		t.Errorf("query plan: %q, err=%v", detail, err)
	}
}

// TestReserveRunSnapshotAndConcurrentRemoval checks that ReserveRun sees
// current following, issues, pull requests and runs inside one immediate
// transaction, handles concurrent unfollow atomically, and rolls back on
// decide errors.
func TestReserveRunSnapshotAndConcurrentRemoval(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	s := opened(t, home)
	following := []Followed{{Repository: "o/r", Project: "p", Name: "one"}}
	if err := s.Follow(ctx, "o/r", following); err != nil {
		t.Fatal(err)
	}
	if err := s.KeepPoll(ctx, Linear, Poll{},
		IssueWrite([]Issue{
			{
				ID: "i1", Identifier: "SPA-1", Project: "p",
				Answer: answer{Title: "Spec"},
			},
			{
				ID: "i2", Identifier: "SPA-2", Project: "p", Closed: "done",
				Answer: answer{Title: "Closed spec"},
			},
		}),
		PullRequestWrite([]PullRequest{{
			Repository: "o/r", Number: 7,
			Answer: answer{Title: "Pull request 7"},
		}}),
	); err != nil {
		t.Fatal(err)
	}

	// ReadSnapshot sees open and closed issues of followed projects, open pull
	// requests of followed repositories, and all runs consistently.
	gotSnap, err := ReadSnapshot[answer, answer](ctx, s, allIssues[answer],
		openPulls[answer])
	if err != nil || len(gotSnap.Following) != 1 || len(gotSnap.Issues) != 2 ||
		len(gotSnap.PullRequests) != 1 || len(gotSnap.Runs) != 0 {
		t.Fatalf("ReadSnapshot: %+v err=%v", gotSnap, err)
	}

	// Decide declines -> nothing written; ReserveRun also sees closed issues.
	ok, err := ReserveRun[answer, answer](ctx, s, allIssues[answer],
		openPulls[answer],
		func(snap Snapshot[answer, answer]) (Run, bool, error) {
			if len(snap.Following) != 1 || len(snap.Issues) != 2 ||
				len(snap.PullRequests) != 1 || len(snap.Runs) != 0 {
				t.Errorf("unexpected snapshot: %+v", snap)
			}
			return Run{}, false, nil
		})
	if err != nil || ok {
		t.Fatalf("declined reserve: ok=%v err=%v", ok, err)
	}

	// Decide returns a caller error -> propagated cleanly, nothing written.
	wantErr := errors.New("stale criteria")
	ok, err = ReserveRun[answer, answer](ctx, s, allIssues[answer],
		openPulls[answer],
		func(Snapshot[answer, answer]) (Run, bool, error) {
			return Run{}, false, wantErr
		})
	if !errors.Is(err, wantErr) || ok {
		t.Fatalf("error reserve: ok=%v err=%v", ok, err)
	}

	// Concurrent writer (another connection) unfollows o/r while holding
	// BEGIN IMMEDIATE: ReserveRun must wait and then see empty Following.
	r := sampleRun("r-unfollow", "m-unfollow")
	r.Repository, r.Number = "o/r", 7
	other := opened(t, home)
	tx, err := other.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx,
		`delete from following where repository = 'o/r'`); err != nil {
		t.Fatal(err)
	}
	done := make(chan bool, 1)
	errCh := make(chan error, 1)
	go func() {
		reserved, rErr := ReserveRun[answer, answer](ctx, s, allIssues[answer],
			openPulls[answer],
			func(snap Snapshot[answer, answer]) (Run, bool, error) {
				if len(snap.Following) == 0 {
					return Run{}, false, nil
				}
				return r, true, nil
			})
		done <- reserved
		errCh <- rErr
	}()
	// Commit the unfollow so ReserveRun's immediate tx acquires the lock and
	// observes the committed removal.
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if reserved, rErr := <-done, <-errCh; reserved || rErr != nil {
		t.Fatalf("after concurrent unfollow: reserved=%v err=%v", reserved, rErr)
	}
}

// TestRunLifecycleAndDelivery checks process recording, state transitions,
// preservation of fields across posting -> completed, post attempt tracking,
// terminal state protection, and sub-second timestamp fidelity.
func TestRunLifecycleAndDelivery(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	r := sampleRun("run-life", "marker-life")
	reserveOne(t, s, r)

	started := time.Date(2026, 12, 27, 10, 0, 0, 123456789, time.UTC)
	deadline := started.Add(time.Hour)
	err := s.RecordRunProcess(ctx, r.ID, ProcessIdentity{
		PID: 4242, ProcStart: "1798365600.123456", SessionID: 4242,
		StartedAt: started, DeadlineAt: deadline,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Running -> posting with NUL bytes in text fields (stripped cleanly).
	endedAt := started.Add(15 * time.Minute)
	err = s.TransitionRun(ctx, RunTransition{
		ID:           r.ID,
		FromState:    RunRunning,
		ToState:      RunPosting,
		Reason:       "awaiting\x00 post",
		Verdict:      "changes\x00 needed",
		Conversation: "conv-\x00uuid-1",
		EndedAt:      endedAt,
		ResultJSON:   `{"form":"zk ` + "\x00" + `review","version":1}`,
	})
	if err != nil {
		t.Fatal(err)
	}

	// RecordRunProcess must now fail because state is posting, not running.
	if err := s.RecordRunProcess(ctx, r.ID, ProcessIdentity{PID: 1}); !errors.Is(
		err, ErrRunState,
	) {
		t.Errorf("RecordRunProcess on posting: %v", err)
	}

	// Record send intent first, then schedule retry clearing pending flag, then
	// schedule another wait keeping post_sent_at untouched.
	sentAt := endedAt.Add(time.Second)
	nextAt := sentAt.Add(5 * time.Minute)
	if err := s.RecordPostAttempt(ctx, PostAttempt{
		ID: r.ID, Attempted: true, SentAt: sentAt, NextPostAt: nextAt,
		Reason: "sending",
	}); err != nil {
		t.Fatal(err)
	}
	got, found, err := ReadRun(ctx, s, r.ID)
	if err != nil || !found || got.PostAttempts != 1 ||
		!got.PostSentAt.Equal(sentAt) || !got.NextPostAt.Equal(nextAt) {
		t.Fatalf("after attempt: found=%v err=%v got=%+v", found, err, got)
	}
	retryAt := nextAt.Add(5 * time.Minute)
	if err := s.RecordPostAttempt(ctx, PostAttempt{
		ID: r.ID, ClearPending: true, NextPostAt: retryAt, Reason: "502",
	}); err != nil {
		t.Fatal(err)
	}
	got, _, err = ReadRun(ctx, s, r.ID)
	if err != nil || !got.PostSentAt.IsZero() || got.PostAttempts != 1 ||
		!got.NextPostAt.Equal(retryAt) || got.Reason != "502" {
		t.Fatalf("after clear pending: err=%v got=%+v", err, got)
	}
	laterAt := retryAt.Add(time.Minute)
	if err := s.RecordPostAttempt(ctx, PostAttempt{
		ID: r.ID, NextPostAt: laterAt, Reason: "rate limited",
	}); err != nil {
		t.Fatal(err)
	}

	// ReadUnfinishedRuns includes posting run.
	unfinished, err := ReadUnfinishedRuns(ctx, s)
	if err != nil || len(unfinished) != 1 || unfinished[0].ID != r.ID {
		t.Fatalf("ReadUnfinishedRuns: %+v %v", unfinished, err)
	}

	// Posting -> completed preserves verdict, conversation, ended_at,
	// result_json, and strips any NUL byte in review_url.
	reviewURL := "https://github.com/owner/repo/pull/140#pullrequestreview-9"
	if err := s.TransitionRun(ctx, RunTransition{
		ID: r.ID, FromState: RunPosting, ToState: RunCompleted,
		ReviewURL: reviewURL + "\x00",
	}); err != nil {
		t.Fatal(err)
	}
	got, found, err = ReadRun(ctx, s, r.ID)
	if err != nil || !found {
		t.Fatalf("ReadRun: found=%v err=%v", found, err)
	}
	want := r
	want.State = RunCompleted
	want.Reason = ""
	want.Verdict = "changes needed"
	want.Conversation = "conv-uuid-1"
	want.PID, want.ProcStart, want.SessionID = 4242, "1798365600.123456", 4242
	want.StartedAt, want.DeadlineAt, want.EndedAt = started, deadline, endedAt
	want.ResultJSON = `{"form":"zk review","version":1}`
	want.PostAttempts = 1
	want.NextPostAt = laterAt
	want.ReviewURL = reviewURL
	if !reflect.DeepEqual(got, want) {
		t.Errorf("completed run:\ngot  %+v\nwant %+v", got, want)
	}
	if unfinished, err := ReadUnfinishedRuns(ctx, s); err != nil ||
		len(unfinished) != 0 {
		t.Errorf("ReadUnfinishedRuns after complete: %v %v", unfinished, err)
	}

	// Terminal state and invalid transitions must fail with ErrRunState.
	for _, tr := range []RunTransition{
		{ID: r.ID, FromState: RunCompleted, ToState: RunFailed},
		{ID: r.ID, FromState: RunRunning, ToState: RunRunning},
		{ID: r.ID, FromState: RunRunning, ToState: RunPosting},
		{ID: "missing", FromState: RunRunning, ToState: RunFailed},
	} {
		if err := s.TransitionRun(ctx, tr); !errors.Is(err, ErrRunState) {
			t.Errorf("TransitionRun(%+v): got %v, want ErrRunState", tr, err)
		}
	}
}

// TestRunErrorsAndCancellation checks corrupt timestamps, closed DB errors,
// and context cancellation during ReserveRun and updateRun commits/rollbacks.
func TestRunErrorsAndCancellation(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	r := sampleRun("run-err", "marker-err")
	reserveOne(t, s, r)

	// Missing run returns found=false, err=nil.
	if _, found, err := ReadRun(ctx, s, "missing"); err != nil || found {
		t.Errorf("ReadRun missing: found=%v err=%v", found, err)
	}

	// Corrupt stored timestamp fails ReadRun and ReserveRun snapshot read.
	if _, err := s.db.ExecContext(ctx,
		`update runs set started_at = 'not-a-time' where id = ?`, r.ID,
	); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadRun(ctx, s, r.ID); err == nil ||
		!strings.Contains(err.Error(), "a stored run timestamp") {
		t.Errorf("ReadRun corrupt timestamp: %v", err)
	}
	if _, err := ReserveRun[answer, answer](ctx, s, allIssues[answer],
		openPulls[answer],
		func(Snapshot[answer, answer]) (Run, bool, error) {
			return Run{}, false, nil
		}); err == nil || !strings.Contains(err.Error(), "a stored run timestamp") {
		t.Errorf("ReserveRun corrupt timestamp: %v", err)
	}
	// Restore valid timestamp for query-hook cancellation tests.
	if _, err := s.db.ExecContext(ctx,
		`update runs set started_at = '' where id = ?`, r.ID,
	); err != nil {
		t.Fatal(err)
	}

	// Cancel before COMMIT and ROLLBACK in ReserveRun and updateRun.
	cancelHook := func(st Store, word string) (Store, context.Context) {
		c, cancel := context.WithCancel(ctx)
		st.db = st.db.WithQueryHook(before{word, func() {
			cancel()
			conn, err := st.db.Conn(ctx)
			if err == nil {
				err = conn.Close()
			}
			if err != nil {
				t.Error(err)
			}
		}})
		return st, c
	}

	sCommit, cCommit := cancelHook(s, "COMMIT")
	r2 := sampleRun("run-c1", "marker-c1")
	r2.Number = 200
	_, err := ReserveRun[answer, answer](cCommit, sCommit, allIssues[answer],
		openPulls[answer],
		func(Snapshot[answer, answer]) (Run, bool, error) {
			return r2, true, nil
		})
	wantCancelled(t, s, err)

	sRollback, cRollback := cancelHook(s, "ROLLBACK")
	_, err = ReserveRun[answer, answer](cRollback, sRollback, allIssues[answer],
		openPulls[answer],
		func(Snapshot[answer, answer]) (Run, bool, error) {
			return Run{}, false, nil
		})
	wantCancelled(t, s, err)

	sUpd, cUpd := cancelHook(s, "COMMIT")
	err = sUpd.RecordRunProcess(cUpd, r.ID, ProcessIdentity{PID: 99})
	wantCancelled(t, s, err)

	// Closed DB fails BeginTx and reads.
	closedStore := opened(t, t.TempDir())
	if err := closedStore.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ReserveRun[answer, answer](ctx, closedStore, allIssues[answer],
		openPulls[answer],
		func(Snapshot[answer, answer]) (Run, bool, error) {
			return Run{}, false, nil
		}); err == nil {
		t.Error("ReserveRun on closed DB succeeded")
	}
	if err := closedStore.RecordRunProcess(
		ctx, "x", ProcessIdentity{},
	); err == nil {
		t.Error("RecordRunProcess on closed DB succeeded")
	}
	if _, _, err := ReadRun(ctx, closedStore, "x"); err == nil {
		t.Error("ReadRun on closed DB succeeded")
	}
	// NUL byte in lookup key fails query scan cleanly.
	if _, err := ReadRuns(ctx, s, "owner/repo\x00", 140); err == nil {
		t.Error("ReadRuns with NUL byte succeeded")
	}
}
