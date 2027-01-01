package pullrequest

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/poll"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker"
	"github.com/spacelions/zhongkui/internal/workflow"
)

const testConfig = `[protected]
documents = ["AGENTS.md"]

[roles.coding]
vendor = "claude"
model = "sonnet"

[roles.acceptance]
vendor = "gemini"
model = "gemini-4-neon-xhigh"

[questions."the security needs a review"]
yes_if = [
  { fact = "added lines", contains = ["os/exec"] },
]
`

func openTestStore(t *testing.T, home string) store.Store {
	t.Helper()
	s := store.New(home)
	err := s.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func execSQL(t *testing.T, home string, statements ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(home, "Library",
		"Application Support", "zk", "zk.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range statements {
		if _, err := db.ExecContext(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

// memPullRequests is an in-memory PullRequests fake for worker tests.
type memPullRequests struct {
	mu          sync.Mutex
	prs         []forge.PullRequest
	branches    forge.MainBranches
	readErr     error
	branchesErr error
}

func (m *memPullRequests) set(
	mainSHA string, prs ...forge.PullRequest,
) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prs = slices.Clone(prs)
	if mainSHA == "" {
		m.branches = nil
		return
	}
	m.branches = forge.MainBranches{
		"o/r": {
			SHA: mainSHA, Settings: forge.SettingsPresent,
			SettingsText: testConfig, Rules: forge.RulesKnown,
		},
	}
}

func (m *memPullRequests) setErr(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.readErr = err
}

func (m *memPullRequests) setBranchesErr(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.branchesErr = err
}

func (m *memPullRequests) Open(
	context.Context, []string,
) ([]forge.PullRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readErr != nil {
		return nil, m.readErr
	}
	var open []forge.PullRequest
	for _, p := range m.prs {
		if p.State == forge.PullRequestOpen {
			open = append(open, p)
		}
	}
	return open, nil
}

func (m *memPullRequests) One(
	_ context.Context, repo string, number int,
) (forge.PullRequest, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readErr != nil {
		return forge.PullRequest{}, false, m.readErr
	}
	want := forge.PullRequestKey(repo, number)
	for _, p := range m.prs {
		if p.Key() == want {
			return p, true, nil
		}
	}
	return forge.PullRequest{}, false, nil
}

func (m *memPullRequests) MainBranches(
	context.Context,
) (forge.MainBranches, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readErr != nil {
		return nil, m.readErr
	}
	if m.branchesErr != nil {
		return nil, m.branchesErr
	}
	return m.branches, nil
}

func makeDomainPullRequest(
	number int, title, headSHA string, created time.Time, fork bool,
) forge.PullRequest {
	origin := forge.OriginSame
	if fork {
		origin = forge.OriginFork
	}
	return forge.PullRequest{
		Repository: "o/r", Number: number, Title: title,
		State: forge.PullRequestOpen, Head: headSHA,
		CreatedAt: created, Origin: origin,
	}
}

func seedFakeRepo(
	t *testing.T, mainSHA string, pullRequests ...forge.PullRequest,
) *memPullRequests {
	t.Helper()
	m := &memPullRequests{}
	m.set(mainSHA, pullRequests...)
	return m
}

type fakePollStandings struct {
	standings poll.Standings
}

func (f fakePollStandings) Standings(context.Context) (poll.Standings, error) {
	return f.standings, nil
}

type fakeFollowingStore struct {
	list follow.List
	err  error
}

func (f fakeFollowingStore) Load(context.Context) (follow.List, error) {
	if f.err != nil {
		return follow.List{}, f.err
	}
	return f.list, nil
}

func defaultFollowed(t *testing.T) fakeFollowingStore {
	t.Helper()
	return fakeFollowingStore{list: mustList(t, "o/r", "p1", "one")}
}

func TestWorkerOldestFirstAndStableWaitSince(t *testing.T) {
	orderFile := filepath.Join(t.TempDir(), "order.log")
	mainSHA, head1, head2, _, hookPath := setupBareRemote(t)
	hook := `case "$*" in *"+` + head1 + `:"*) echo 1 >> "` + orderFile + `" ;;` +
		` *"+` + head2 + `:"*) echo 2 >> "` + orderFile + `" ;; esac` + "\n"
	if err := os.WriteFile(hookPath, []byte(hook), 0o600); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	s := openTestStore(t, home)
	t1 := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	// Insert #2 (newer) and #1 (older) plus a legacy row without fork.
	older := makeDomainPullRequest(1, "feat[SPA-0]: older", head1, t1, false)
	newer := makeDomainPullRequest(2, "feat[SPA-0]: newer", head2, t2, false)
	legacy := forge.PullRequest{
		Repository: "o/r", Number: 3, Title: "feat[SPA-0]: legacy",
		State: forge.PullRequestOpen,
	}
	prStore := seedFakeRepo(t, mainSHA, newer, older, legacy)
	// Record a fetch failure for closed #99 so failure pruning runs.
	var logBuf bytes.Buffer
	wake := make(chan struct{}, 1)
	w := NewWorker(
		s, reads(t, prStore),
		home,
		slog.New(slog.NewTextHandler(&logBuf, nil)), wake,
	)
	w.diffs.failures["o/r#99"] = diffFailure{mainSHA: mainSHA, headSHA: head1}

	// First sweep visits #1 before #2 and drops legacy #3.
	if _, err := w.sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.diffs.failures["o/r#99"]; ok {
		t.Error("stale failure was not pruned")
	}
	order, err := os.ReadFile(orderFile)
	if err != nil || strings.TrimSpace(string(order)) != "1\n2" {
		t.Errorf("fetch order = %q, err = %v", string(order), err)
	}
	st1, err := store.ReadState(t.Context(), s)
	if err != nil || len(st1.Reviews) != 2 || st1.Reviews["o/r#3"].HasInput {
		t.Fatalf("after first sweep = %+v, %v", st1.Reviews, err)
	}
	if st1.Reviews["o/r#1"].Path != "full" ||
		len(st1.Reviews["o/r#2"].Actions) != 3 ||
		len(st1.Reviews["o/r#2"].WaitSince) != 2 {
		t.Fatalf("decisions = %+v", st1.Reviews)
	}
	step := assemblepullrequest.StepReview
	since1 := st1.Reviews["o/r#1"].WaitSince[step]
	if since1.IsZero() {
		t.Fatal("missing WaitSince on first sweep")
	}

	// Second identical sweep preserves WaitSince and performs zero DB writes.
	if _, err := w.sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	st2, err := store.ReadState(t.Context(), s)
	if err != nil || !st2.Reviews["o/r#1"].WaitSince[step].Equal(since1) {
		t.Fatalf("WaitSince changed: %+v vs %v", st2.Reviews["o/r#1"], since1)
	}

	// Brand-new Worker with a cold in-memory diff cache (simulating a service
	// restart) preserves WaitSince verbatim instead of overwriting it with an
	// interim "need diff" record.
	restarted := NewWorker(
		s, reads(t, prStore),
		home,
		slog.New(slog.NewTextHandler(&logBuf, nil)), wake,
	)
	if _, err := restarted.sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	st3, err := store.ReadState(t.Context(), s)
	if err != nil || !st3.Reviews["o/r#1"].WaitSince[step].Equal(since1) {
		t.Fatalf("WaitSince lost across restart: %+v vs %v",
			st3.Reviews["o/r#1"], since1)
	}
}

func TestWorkerPreemptAndRereadDuringFetch(t *testing.T) {
	// Part 1: update #1 in SQLite WHILE fake git holds head1 fetch (without
	// sending a wake), proving a single sweep re-reads #1 instead of keeping
	// its pre-fetch snapshot.
	t1 := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	ready := filepath.Join(t.TempDir(), "ready")
	release := filepath.Join(t.TempDir(), "release")
	mainSHA, head1, head2, _, hookPath := setupBareRemote(t)
	hook := `case "$*" in *"+` + head1 + `:"*) : > "` + ready + `"; ` +
		`while [ ! -f "` + release + `" ]; do :; done ;; esac` + "\n"
	if err := os.WriteFile(hookPath, []byte(hook), 0o600); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	s := openTestStore(t, home)
	first := makeDomainPullRequest(1, "feat[SPA-0]: one", head1, t1, false)
	second := makeDomainPullRequest(
		2, "feat[SPA-0]: two", head2, t1.Add(time.Minute), false,
	)
	prStore := seedFakeRepo(t, mainSHA, first, second)

	updated := makeDomainPullRequest(1, "feat[SPA-0]: one", head2, t1, false)
	updateErr := make(chan error, 1)
	go func() {
		for {
			if _, err := os.Stat(ready); err == nil {
				prStore.set(mainSHA, updated, second)
				updateErr <- nil
				_ = os.WriteFile(release, []byte("go"), 0o600)
				return
			}
			<-time.After(5 * time.Millisecond)
		}
	}()

	wake := make(chan struct{}, 1)
	var logBuf bytes.Buffer
	w := NewWorker(
		s, reads(t, prStore),
		home,
		slog.New(slog.NewTextHandler(&logBuf, nil)), wake,
	)
	if _, err := w.sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-updateErr; err != nil {
		t.Fatal(err)
	}
	st, err := store.ReadState(t.Context(), s)
	if err != nil || st.Reviews["o/r#1"].HeadSHA != head2 ||
		st.Reviews["o/r#2"].HeadSHA != head2 {
		t.Fatalf("expected immediate re-read to head2, got %+v, %v",
			st.Reviews, err)
	}

	// Part 2: run Worker.Run under -race with coalesced wake signals.
	_ = os.Remove(hookPath)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()

	prStore.set(mainSHA,
		makeDomainPullRequest(1, "feat[SPA-0]: one", head1, t1, false),
		second,
	)
	for range 3 {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		cur, err := store.ReadState(t.Context(), s)
		if err == nil && cur.Reviews["o/r#1"].HeadSHA == head1 {
			break
		}
		<-time.After(10 * time.Millisecond)
	}
	cur, err := store.ReadState(t.Context(), s)
	if err != nil || cur.Reviews["o/r#1"].HeadSHA != head1 {
		t.Fatalf("Run did not pick up coalesced wake: %+v, %v",
			cur.Reviews, err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run returned %v", err)
	}
}

func TestWorkerEarlyBreakOnWakeAfterFetch(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	fifo := filepath.Join(t.TempDir(), "sync")
	ready := filepath.Join(t.TempDir(), "ready")
	mainSHA, head1, head2, _, hookPath := setupBareRemote(t)
	hook := `case "$*" in *"+` + head1 + `:"*) : > "` + ready + `"; ` +
		`while [ ! -f "` + fifo + `" ]; do :; done ;; esac` + "\n"
	if err := os.WriteFile(hookPath, []byte(hook), 0o600); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	s := openTestStore(t, home)
	first := makeDomainPullRequest(1, "feat[SPA-0]: one", head1, t1, false)
	second := makeDomainPullRequest(
		2, "feat[SPA-0]: two", head2, t1.Add(time.Minute), false,
	)
	prStore := seedFakeRepo(t, mainSHA, first, second)

	wake := make(chan struct{}, 1)
	var logBuf bytes.Buffer
	w := NewWorker(
		s, reads(t, prStore),
		home,
		slog.New(slog.NewTextHandler(&logBuf, nil)), wake,
	)
	go func() {
		for {
			if _, err := os.Stat(ready); err == nil {
				wake <- struct{}{}
				_ = os.WriteFile(fifo, []byte("go"), 0o600)
				return
			}
			<-time.After(5 * time.Millisecond)
		}
	}()
	if _, err := w.sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	st, err := store.ReadState(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	// Early break stopped after #1 fetched while wake was pending.
	if st.Reviews["o/r#1"].HeadSHA != head1 || st.Reviews["o/r#2"].HasInput {
		t.Fatalf("expected early break after #1, got %+v", st.Reviews)
	}
}

func TestWorkerBackoffRetryWithSynctest(t *testing.T) {
	badHead := strings.Repeat("e", 40)
	mainSHA, head1, _, _, _ := setupBareRemote(t)
	home := t.TempDir()
	s := openTestStore(t, home)
	t1 := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	badPull := makeDomainPullRequest(
		1, "feat[SPA-0]: bad commit", badHead, t1, false,
	)
	goodPull := makeDomainPullRequest(
		2, "feat[SPA-0]: good sibling", head1, t1.Add(time.Minute), false,
	)
	prStore := seedFakeRepo(t, mainSHA, badPull, goodPull)

	// Verify 5-minute backoff for #1 does not block sibling #2.
	wake := make(chan struct{}, 1)
	var logBuf bytes.Buffer
	w := NewWorker(
		s, reads(t, prStore),
		home,
		slog.New(slog.NewTextHandler(&logBuf, nil)), wake,
	)
	due, err := w.sweep(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if due.IsZero() ||
		!strings.Contains(logBuf.String(), "git diff fetch failed") {
		t.Fatalf("due=%v log=%q", due, logBuf.String())
	}
	st, err := store.ReadState(t.Context(), s)
	if err != nil || st.Reviews["o/r#1"].WaitDue.IsZero() ||
		st.Reviews["o/r#2"].Path != "full" {
		t.Fatalf("reviews = %+v, %v", st.Reviews, err)
	}

	// Verify wait() wakes on timer deadline in synctest without real delay.
	synctest.Test(t, func(t *testing.T) {
		bubbleWake := make(chan struct{}, 1)
		bw := &Worker{wake: bubbleWake}
		before := time.Now()
		if !bw.wait(t.Context(), before.Add(diffRetryDelay)) {
			t.Fatal("wait returned false on timer")
		}
		if took := time.Since(before); took != diffRetryDelay {
			t.Errorf("took %v, want %v", took, diffRetryDelay)
		}
		// Wake via channel while timer is active.
		bubbleWake <- struct{}{}
		if !bw.wait(t.Context(), time.Now().Add(time.Hour)) {
			t.Fatal("wait returned false on wake with timer")
		}
		// Context cancel with and without timer.
		cctx, cancel := context.WithCancel(t.Context())
		go func() {
			<-time.After(time.Second)
			cancel()
		}()
		if bw.wait(cctx, time.Time{}) {
			t.Fatal("wait returned true on cancel without timer")
		}
		cctx2, cancel2 := context.WithCancel(t.Context())
		go func() {
			<-time.After(time.Second)
			cancel2()
		}()
		if bw.wait(cctx2, time.Now().Add(time.Hour)) {
			t.Fatal("wait returned true on cancel with timer")
		}
		if bw.wait(cctx2, time.Time{}) {
			t.Fatal("wait returned true on already-canceled ctx")
		}
	})
}

func TestWorkerErrorPathsAndDecisions(t *testing.T) {
	home := t.TempDir()
	s := openTestStore(t, home)
	var logBuf bytes.Buffer
	wake := make(chan struct{}, 1)
	w := NewWorker(
		s, reads(t, &memPullRequests{}),
		home,
		slog.New(slog.NewTextHandler(&logBuf, nil)), wake,
	)

	// Sweep on empty DB succeeds and skips KeepReviews.
	if _, err := w.sweep(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Canceled fetchDiff returns context error cleanly.
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := w.fetchDiff(canceled, diffTarget{
		pullRequestKey: "o/r#1", repo: "o/r",
		mainSHA: strings.Repeat("a", 40), headSHA: strings.Repeat("b", 40),
	}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled fetchDiff = %v", err)
	}
	// Run exits cleanly when canceled before sweep.
	if err := w.Run(canceled); err != nil {
		t.Errorf("Run on canceled ctx = %v", err)
	}

	// Canceled context during fetchDiff inside sweep returns ctx err.
	readyCancel := filepath.Join(t.TempDir(), "ready_cancel")
	mainC, headC, _, _, hookC := setupBareRemote(t)
	cancelHook := `case "$*" in *"+` + headC + `:"*) : > "` + readyCancel +
		`"; while :; do :; done ;; esac` + "\n"
	if err := os.WriteFile(hookC, []byte(cancelHook), 0o600); err != nil {
		t.Fatal(err)
	}
	homeC := t.TempDir()
	sC := openTestStore(t, homeC)
	hangingPull := makeDomainPullRequest(
		1, "feat[SPA-0]: hang", headC, time.Now(), false,
	)
	prStoreC := seedFakeRepo(t, mainC, hangingPull)
	wC := NewWorker(
		sC, reads(t, prStoreC),
		homeC,
		slog.New(slog.NewTextHandler(&logBuf, nil)), wake,
	)
	cctx, ccancel := context.WithCancel(t.Context())
	go func() {
		for {
			if _, err := os.Stat(readyCancel); err == nil {
				ccancel()
				return
			}
			<-time.After(5 * time.Millisecond)
		}
	}()
	if _, err := wC.sweep(cctx); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled sweep = %v", err)
	}

	// acquireDiff returns nil cleanly when pull request or main metadata is
	// missing.
	if err := wC.acquireDiff(t.Context(), Candidate{
		Repository: "o/r", Number: 99, Key: "o/r#99",
	}); err != nil {
		t.Errorf("acquireDiff(missing pull request) = %v", err)
	}
	// Main branch has no commit, so no main branch is kept.
	prStoreC.set("", hangingPull)
	if err := wC.acquireDiff(t.Context(), Candidate{
		Repository: "o/r", Number: 1, Key: "o/r#1",
	}); err != nil {
		t.Errorf("acquireDiff(missing main) = %v", err)
	}

	// Unified snapshot feeds stored runs (here a running run on an older head
	// triggering ActionStop) AND closed linked Linear issues into
	// refreshDecisions in a single transaction.
	homeU := t.TempDir()
	sU := openTestStore(t, homeU)
	nowU := time.Now().UTC().Round(0)
	closedPull := makeDomainPullRequest(
		1, "feat[SPA-42]: linked closed issue", headC, nowU, false,
	)
	prStoreU := seedFakeRepo(t, mainC, closedPull)
	closedIssue := mustIssue(t, tracker.IssueFields{
		ID: "iss-42", Identifier: "SPA-42",
		Description: "## Acceptance criteria\n- AC1: works",
		Project:     tracker.Project{ID: "p1"},
	})
	if _, err := store.ReserveRun(
		t.Context(), sU, func(store.Snapshot) (store.Run, bool, error) {
			return store.Run{
				ID: "run-u1", Repository: "o/r", Number: 1,
				Role: assemblepullrequest.StepReview, Round: 1,
				Vendor: "gemini", Model: "m", HeadSHA: strings.Repeat("0", 40),
				MainSHA: mainC, FormVersion: 1, State: store.RunRunning,
				Marker: "m1", StartedAt: nowU, DeadlineAt: nowU.Add(time.Hour),
			}, true, nil
		},
	); err != nil {
		t.Fatal(err)
	}
	wU := NewWorker(
		sU, reads(t, prStoreU, closedIssue),
		homeU,
		slog.New(slog.NewTextHandler(&logBuf, nil)), wake,
	)
	candsU, _, err := wU.refreshDecisions(t.Context())
	hasStop := len(candsU) == 1 && slices.ContainsFunc(
		candsU[0].Decision.Actions,
		func(a workflow.Action) bool { return a.Kind == workflow.ActionStop },
	)
	// The closed issue is read too, so its criteria are known.
	if err != nil || len(candsU) != 1 ||
		!candsU[0].Decision.Criteria.Value.HasIssue ||
		!slices.Equal(candsU[0].Decision.Criteria.Value.IDs, []string{"AC1"}) ||
		!hasStop {
		t.Fatalf("sweep cands = %+v, err=%v", candsU, err)
	}

	// firstMissingDiff skips pull requests already attempted for the same head
	// so an uncacheable older fetch cannot starve a younger pull request.
	needDec := assemblepullrequest.Decision{
		Input:   assemblepullrequest.Input{Head: "h1"},
		Actions: []workflow.Action{{Kind: workflow.ActionNeed}},
	}
	gotNeed, ok := firstMissingDiff(
		[]Candidate{
			{Key: "o/r#1", Decision: needDec},
			{Key: "o/r#2", Decision: needDec},
		},
		map[diffAttempt]bool{{key: "o/r#1", head: "h1"}: true},
	)
	if !ok || gotNeed.Key != "o/r#2" {
		t.Fatalf("firstMissingDiff skipped = (%+v, %v)", gotNeed, ok)
	}

	// Corrupt stored review decisions propagate an error from Run.
	mainSHA := strings.Repeat("a", 40)
	linkedPull := makeDomainPullRequest(
		1, "feat[SPA-10]: linked", strings.Repeat("b", 40), time.Now(), false,
	)
	prStore := seedFakeRepo(t, mainSHA, linkedPull)
	w.pullRequests = prStore
	execSQL(t, home,
		`insert or replace into state values ('reviews', 'not JSON')`)
	if err := w.Run(t.Context()); err == nil {
		t.Error("expected error on corrupt review decisions")
	}

	// A table of the store's own that cannot be read fails ReadSnapshot in
	// sweep.
	home2 := t.TempDir()
	s2 := openTestStore(t, home2)
	execSQL(t, home2, `drop table runs`)
	w2 := NewWorker(
		s2, reads(t, &memPullRequests{}),
		home2,
		slog.New(slog.NewTextHandler(&logBuf, nil)), wake,
	)
	if _, err := w2.sweep(t.Context()); err == nil {
		t.Error("expected ReadSnapshot error")
	}

	// What zk follows that cannot be read fails the sweep too.
	followErr := errors.New("followed read failed")
	w2.followed = fakeFollowingStore{err: followErr}.Load
	if _, err := w2.sweep(t.Context()); !errors.Is(err, followErr) {
		t.Error("expected an error reading what zk follows:", err)
	}

	// A read failure inside acquireDiff.
	home3 := t.TempDir()
	s3 := openTestStore(t, home3)
	prStore3 := &memPullRequests{}
	prStore3.setErr(errors.New("pull request read failed"))
	w3 := NewWorker(
		s3, reads(t, prStore3),
		home3,
		slog.New(slog.NewTextHandler(&logBuf, nil)), wake,
	)
	if err := w3.acquireDiff(t.Context(), Candidate{
		Repository: "o/r", Number: 1, Key: "o/r#1",
	}); err == nil {
		t.Error("expected a read error")
	}

	// Direct coverage of workerDue, earlierDue and toStoredDecision /
	// preserveWaitSince branches.
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	d1, d2 := now.Add(time.Minute), now.Add(2*time.Minute)
	if got := workerDue(now, assemblepullrequest.Decision{
		HasInput: true,
		Actions:  []workflow.Action{{Due: d2}, {Due: d1}},
	}); !got.Equal(d1) {
		t.Errorf("workerDue = %v, want %v", got, d1)
	}
	if got := workerDue(now, assemblepullrequest.Decision{
		HasInput: false, Actions: []workflow.Action{{Due: d1}},
	}); !got.IsZero() {
		t.Errorf("workerDue without input = %v", got)
	}

	testDecisionWaitSince(t, now)
}

func TestWorkerSurvivesDamagedMainBranches(t *testing.T) {
	mainSHA, head1, _, _, _ := setupBareRemote(t)
	home := t.TempDir()
	s := openTestStore(t, home)
	t1 := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	pr := makeDomainPullRequest(1, "feat[SPA-0]: one", head1, t1, false)
	prStore := seedFakeRepo(t, mainSHA, pr)
	var logBuf bytes.Buffer
	wake := make(chan struct{}, 1)
	w := NewWorker(
		s, reads(t, prStore), home,
		slog.New(slog.NewTextHandler(&logBuf, nil)), wake,
	)

	// Seed a saved review decision before main_branches becomes damaged.
	if _, err := w.sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	before, err := store.ReadState(t.Context(), s)
	if err != nil || before.Reviews["o/r#1"].Path != "full" {
		t.Fatalf("seed reviews = %+v, err = %v", before.Reviews, err)
	}

	const warnMsg = "stored main-branch data is damaged; waiting for forge poll"
	badErr := errors.Join(forge.ErrMainBranches, errors.New("corrupt json"))
	prStore.setBranchesErr(badErr)

	// Repeated sweeps and acquireDiff stay alive, preserve reviews, and warn once.
	if _, err := w.sweep(t.Context()); err != nil {
		t.Fatalf("sweep 1 on ErrMainBranches = %v", err)
	}
	if _, err := w.sweep(t.Context()); err != nil {
		t.Fatalf("sweep 2 on ErrMainBranches = %v", err)
	}
	if err := w.acquireDiff(t.Context(), Candidate{
		Repository: "o/r", Number: 1, Key: "o/r#1",
	}); err != nil {
		t.Fatalf("acquireDiff on ErrMainBranches = %v", err)
	}
	after, err := store.ReadState(t.Context(), s)
	if err != nil || after.Reviews["o/r#1"].Path != "full" ||
		!after.Reviews["o/r#1"].WaitSince[assemblepullrequest.StepReview].Equal(
			before.Reviews["o/r#1"].WaitSince[assemblepullrequest.StepReview],
		) {
		t.Fatalf("reviews not preserved: %+v vs %+v, err=%v",
			after.Reviews, before.Reviews, err)
	}
	if got := strings.Count(logBuf.String(), warnMsg); got != 1 {
		t.Fatalf("warn count = %d, want 1; log = %q", got, logBuf.String())
	}

	// Healing resets the warning flag so a later damage episode warns again.
	prStore.setBranchesErr(nil)
	if _, err := w.sweep(t.Context()); err != nil {
		t.Fatalf("sweep after heal = %v", err)
	}
	prStore.setBranchesErr(badErr)
	if err := w.acquireDiff(t.Context(), Candidate{
		Repository: "o/r", Number: 1, Key: "o/r#1",
	}); err != nil {
		t.Fatalf("acquireDiff on second episode = %v", err)
	}
	if got := strings.Count(logBuf.String(), warnMsg); got != 2 {
		t.Fatalf("warn count after heal = %d, want 2; log = %q", got, logBuf.String())
	}
	prStore.setBranchesErr(nil)
	if err := w.acquireDiff(t.Context(), Candidate{
		Repository: "o/r", Number: 1, Key: "o/r#1",
	}); err != nil {
		t.Fatalf("acquireDiff after heal = %v", err)
	}
	prStore.setBranchesErr(badErr)
	if _, err := w.sweep(t.Context()); err != nil {
		t.Fatalf("sweep on third episode = %v", err)
	}
	if got := strings.Count(logBuf.String(), warnMsg); got != 3 {
		t.Fatalf("warn count after acquireDiff heal = %d, want 3; log = %q",
			got, logBuf.String())
	}

	// Non-ErrMainBranches errors still fail closed.
	dbErr := errors.New("sqlite disk error")
	prStore.setBranchesErr(dbErr)
	if _, err := w.sweep(t.Context()); !errors.Is(err, dbErr) {
		t.Fatalf("sweep on DB error = %v, want %v", err, dbErr)
	}
	if err := w.acquireDiff(t.Context(), Candidate{
		Repository: "o/r", Number: 1, Key: "o/r#1",
	}); !errors.Is(err, dbErr) {
		t.Fatalf("acquireDiff on DB error = %v, want %v", err, dbErr)
	}
}

func testDecisionWaitSince(t *testing.T, now time.Time) {
	t.Helper()
	earlier := now.Add(-time.Hour)
	// Skipped produces nil WaitSince.
	sk := toStoredDecision(
		now, assemblepullrequest.Decision{Skipped: true}, store.ReviewDecision{},
	)
	if sk.WaitSince != nil {
		t.Errorf("skipped WaitSince = %v", sk.WaitSince)
	}
	// Pre-step empty WaitReason -> nil; ActionAsk vs ActionWait preservation.
	emptyPre := toStoredDecision(
		now, assemblepullrequest.Decision{}, store.ReviewDecision{},
	)
	if emptyPre.WaitSince != nil || preStepKind(nil) != "" {
		t.Errorf("empty pre-step = %+v", emptyPre)
	}
	askDec := assemblepullrequest.Decision{
		Input:      assemblepullrequest.Input{Head: "h1"},
		WaitReason: "missing criteria",
		Actions:    []workflow.Action{{Kind: workflow.ActionAsk, Step: "review"}},
	}
	firstAsk := toStoredDecision(earlier, askDec, store.ReviewDecision{})
	againAsk := toStoredDecision(now, askDec, firstAsk)
	if !againAsk.WaitSince[""].Equal(earlier) {
		t.Errorf("pre-step WaitSince not preserved: %+v", againAsk.WaitSince)
	}
	waitDec := assemblepullrequest.Decision{
		Input:      assemblepullrequest.Input{Head: "h1"},
		WaitReason: "waiting for check",
		Actions:    []workflow.Action{{Kind: workflow.ActionWait, Step: "review"}},
	}
	firstWait := toStoredDecision(earlier, waitDec, store.ReviewDecision{})
	againWait := toStoredDecision(now, waitDec, firstWait)
	if !againWait.WaitSince[""].Equal(earlier) {
		t.Errorf("pre-step wait WaitSince not preserved: %+v", againWait.WaitSince)
	}
	// Step-level: ActionDone only -> nil WaitSince.
	doneDec := assemblepullrequest.Decision{
		Input: assemblepullrequest.Input{Head: "h1"}, HasInput: true,
		Path: assemblepullrequest.ScopeFull,
		Rounds: assemblepullrequest.RoundPlan{
			NextRound: map[string]int{assemblepullrequest.StepReview: 2},
		},
		Actions: []workflow.Action{
			{Kind: workflow.ActionDone, Step: assemblepullrequest.StepReview},
			{
				Kind: workflow.ActionWait,
				Step: assemblepullrequest.StepSecurityReview,
			},
		},
	}
	storedDone := toStoredDecision(now, doneDec, store.ReviewDecision{})
	if storedDone.WaitSince != nil ||
		!slices.Equal([]int{storedDone.PrimaryRound}, []int{2}) {
		t.Errorf("storedDone = %+v", storedDone)
	}
}

// reads are the reads of a worker on prStore, as the background service hands
// them.
func reads(
	t *testing.T, prStore PullRequests, issues ...tracker.Issue,
) Reads {
	t.Helper()
	followed := defaultFollowed(t)
	return Reads{
		PullRequests: prStore,
		Issues: func(context.Context, []string) ([]tracker.Issue, error) {
			return issues, nil
		},
		Standings: fakePollStandings{
			standings: poll.Standings{
				Tracker: poll.Standing{Service: "Linear", Current: true},
				Forge:   poll.Standing{Service: "GitHub", Current: true},
			},
		}.Standings,
		Followed: followed.Load,
	}
}
