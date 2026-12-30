package pullrequest

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http/httptest"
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
	"github.com/spacelions/zhongkui/internal/polling"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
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

// fakePullRequests serves pre-seeded pull requests and main branch metadata
// without importing the GitHub adapter.
type fakePullRequests struct {
	mu       sync.Mutex
	prs      map[string]forge.PullRequest
	branches forge.MainBranches
	err      error
}

func newFakePullRequests() *fakePullRequests {
	return &fakePullRequests{
		prs:      map[string]forge.PullRequest{},
		branches: forge.MainBranches{},
	}
}

func (f *fakePullRequests) setMain(repo string, branch forge.MainBranch) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if branch.SHA == "" {
		delete(f.branches, strings.ToLower(repo))
		return
	}
	f.branches[strings.ToLower(repo)] = branch
}

func (f *fakePullRequests) put(prs ...forge.PullRequest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, pr := range prs {
		f.prs[pr.Key()] = pr
	}
}

func (f *fakePullRequests) Open(
	_ context.Context, repos []string,
) ([]forge.PullRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	want := map[string]bool{}
	for _, repo := range repos {
		want[strings.ToLower(repo)] = true
	}
	var out []forge.PullRequest
	for _, pr := range f.prs {
		if want[strings.ToLower(pr.Repository)] &&
			pr.State == forge.PullRequestOpen {
			out = append(out, pr)
		}
	}
	return out, nil
}

func (f *fakePullRequests) One(
	_ context.Context, repo string, number int,
) (forge.PullRequest, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return forge.PullRequest{}, false, f.err
	}
	pr, ok := f.prs[forge.PullRequestKey(repo, number)]
	return pr, ok, nil
}

func (f *fakePullRequests) MainBranches(
	context.Context,
) (forge.MainBranches, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	out := make(forge.MainBranches, len(f.branches))
	maps.Copy(out, f.branches)
	return out, nil
}

// makePullRequest is an open pull request of o/r, from a fork or not, whose
// latest commit passed the Lint check that main requires.
func makePullRequest(
	number int, title, headSHA string, created time.Time, fork bool,
) forge.PullRequest {
	origin := forge.OriginSame
	if fork {
		origin = forge.OriginFork
	}
	return forge.PullRequest{
		Repository: "o/r", Number: number, Title: title,
		State: forge.PullRequestOpen, Head: headSHA, CreatedAt: created,
		Origin: origin,
		RequiredChecks: []forge.RequiredCheckOutcome{
			{Name: "Lint", Outcome: forge.CheckPassed},
		},
	}
}

// gitHub wraps an in-memory pull-request reader fake for worker tests.
type gitHub struct {
	prs *fakePullRequests
}

// keep writes r as the GitHub poll record in home.
func (gitHub) keep(
	ctx context.Context, _ store.Store, home string, r record,
) error {
	return keepRecord(ctx, home, "github", r)
}

// record is the record of a poll, as polling keeps it in the table state.
type record struct {
	Service   time.Time        `json:"service"`
	Following []recordFollowed `json:"following"`
	Asked     time.Time        `json:"asked"`
	Responded time.Time        `json:"answered"`
}

// recordFollowed is what a record keeps of each repository and project that
// zk follows, as polling keeps it.
type recordFollowed struct {
	Repository string `json:"repository"`
	Project    string `json:"project"`
	Name       string `json:"name"`
}

// followedOR is what these tests follow, o/r with project p1, as a record
// keeps it.
var followedOR = []recordFollowed{{Repository: "o/r", Project: "p1", Name: "one"}}

type fakeFollowed struct {
	list follow.List
	err  error
}

func (f fakeFollowed) Now(context.Context) (follow.List, error) {
	if f.err != nil {
		return nil, f.err
	}
	return slices.Clone(f.list), nil
}

func defaultFollowed(t *testing.T) fakeFollowed {
	t.Helper()
	return fakeFollowed{list: follow.List{mustEntry(t, "o/r", "p1", "one")}}
}

// keepRecord keeps r as the record in the row name of the database in home,
// past the store, as polling does.
func keepRecord(ctx context.Context, home, name string, r record) error {
	text, err := json.Marshal(r)
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", filepath.Join(home, "Library",
		"Application Support", "zk", "zk.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx,
		`insert or replace into state values (?, ?)`, name, string(text))
	return errors.Join(err, db.Close())
}

// seedRepo has s follow o/r and populates a fake pull-request reader whose o/r
// has these pull requests and a main at mainSHA, with testConfig as its
// settings and the Lint check required.
func seedRepo(
	t *testing.T, s store.Store, home, mainSHA string,
	pullRequests ...forge.PullRequest,
) gitHub {
	t.Helper()
	ctx := t.Context()
	fake := newFakePullRequests()
	fake.setMain("o/r", forge.MainBranch{
		SHA: mainSHA, Settings: forge.SettingsPresent,
		SettingsText: testConfig, Rules: forge.RulesKnown,
	})
	fake.put(pullRequests...)
	hub := gitHub{prs: fake}
	now := time.Now().UTC().Round(0)
	err := errors.Join(
		s.Started(ctx, store.Service{PID: 1, Version: "v1", Started: now}),
		keepRecord(ctx, home, "linear", record{
			Service: now, Following: followedOR, Asked: now, Responded: now,
		}),
		hub.keep(ctx, s, home, record{
			Service: now, Following: followedOR, Asked: now, Responded: now,
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	return hub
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
	older := makePullRequest(1, "feat[SPA-0]: older", head1, t1, false)
	newer := makePullRequest(2, "feat[SPA-0]: newer", head2, t2, false)
	// GitHub's answer for #3 says neither its head nor whether it comes
	// from a fork, as answers kept before zk asked for them.
	legacy := forge.PullRequest{
		Repository: "o/r", Number: 3, Title: "feat[SPA-0]: legacy",
		State: forge.PullRequestOpen, Origin: forge.OriginUnknown,
	}
	hub := seedRepo(t, s, home, mainSHA, newer, older, legacy)
	// Record a fetch failure for closed #99 so failure pruning runs.
	var logBuf bytes.Buffer
	wake := make(chan struct{}, 1)
	w := NewWorker(
		s, reads(t, s, hub.prs),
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
		s, reads(t, s, hub.prs),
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
	first := makePullRequest(1, "feat[SPA-0]: one", head1, t1, false)
	second := makePullRequest(
		2, "feat[SPA-0]: two", head2, t1.Add(time.Minute), false,
	)
	hub := seedRepo(t, s, home, mainSHA, first, second)

	updated := makePullRequest(1, "feat[SPA-0]: one", head2, t1, false)
	updateErr := make(chan error, 1)
	go func() {
		for {
			if _, err := os.Stat(ready); err == nil {
				hub.prs.put(updated)
				cur, err := store.ReadState(t.Context(), s)
				if err == nil {
					err = hub.keep(t.Context(), s, home, record{
						Service:   cur.Service.Started,
						Following: followedOR,
						Responded: time.Now().UTC().Round(0),
					})
				}
				updateErr <- err
				_ = os.WriteFile(release, []byte("go"), 0o600)
				return
			}
			<-time.After(5 * time.Millisecond)
		}
	}()

	wake := make(chan struct{}, 1)
	var logBuf bytes.Buffer
	w := NewWorker(
		s, reads(t, s, hub.prs),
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

	hub.prs.put(makePullRequest(1, "feat[SPA-0]: one", head1, t1, false))
	curState, err := store.ReadState(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	err = hub.keep(t.Context(), s, home, record{
		Service:   curState.Service.Started,
		Following: followedOR,
		Responded: time.Now().UTC().Round(0),
	})
	if err != nil {
		t.Fatal(err)
	}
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
	first := makePullRequest(1, "feat[SPA-0]: one", head1, t1, false)
	second := makePullRequest(
		2, "feat[SPA-0]: two", head2, t1.Add(time.Minute), false,
	)
	hub := seedRepo(t, s, home, mainSHA, first, second)

	wake := make(chan struct{}, 1)
	var logBuf bytes.Buffer
	w := NewWorker(
		s, reads(t, s, hub.prs),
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
	badPull := makePullRequest(1, "feat[SPA-0]: bad commit", badHead, t1, false)
	goodPull := makePullRequest(
		2, "feat[SPA-0]: good sibling", head1, t1.Add(time.Minute), false,
	)
	hub := seedRepo(t, s, home, mainSHA, badPull, goodPull)

	// Verify 5-minute backoff for #1 does not block sibling #2.
	wake := make(chan struct{}, 1)
	var logBuf bytes.Buffer
	w := NewWorker(
		s, reads(t, s, hub.prs),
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
		s, reads(t, s, newFakePullRequests()),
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
	hangingPull := makePullRequest(
		1, "feat[SPA-0]: hang", headC, time.Now(), false,
	)
	hubC := seedRepo(t, sC, homeC, mainC, hangingPull)
	wC := NewWorker(
		sC, reads(t, sC, hubC.prs),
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
	// GitHub now gives o/r's main no commit, so no main branch is kept.
	hubC.prs.setMain("o/r", forge.MainBranch{})
	nowC := time.Now().UTC().Round(0)
	if err := hubC.keep(t.Context(), sC, homeC, record{
		Service: nowC, Asked: nowC, Responded: nowC,
		Following: followedOR,
	}); err != nil {
		t.Fatal(err)
	}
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
	closedPull := makePullRequest(
		1, "feat[SPA-42]: linked closed issue", headC, nowU, false,
	)
	hubU := seedRepo(t, sU, homeU, mainC, closedPull)
	// Linear has SPA-42 of p1 finished, which a poll keeps.
	linAPI := testutil.NewFakeAPI(200, `{"data":{"list":{"pageInfo":{},`+
		`"nodes":[{"id":"iss-42","identifier":"SPA-42",`+
		`"description":"## Acceptance criteria\n- AC1: works",`+
		`"state":{"type":"completed"},"project":{"id":"p1"}}]}}}`)
	linServer := httptest.NewServer(linAPI)
	t.Cleanup(linServer.Close)
	failure, err := tracker.NewPollCommand(linServer.URL,
		func(context.Context) (string, error) { return "a-key", nil }, sU,
	).Run(t.Context(), tracker.Poll{Projects: []string{"p1"}, Asked: nowU})
	if err == nil && failure != nil {
		err = errors.New(failure.Reason)
	}
	// The poll is of the service that seedRepo started, so it is current.
	stateU, stateErr := store.ReadState(t.Context(), sU)
	err = errors.Join(err, stateErr)
	if err == nil {
		err = keepRecord(t.Context(), homeU, "linear", record{
			Service:   stateU.Service.Started,
			Following: followedOR,
			Asked:     nowU, Responded: nowU,
		})
	}
	if err != nil {
		t.Fatal(err)
	}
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
		sU, reads(t, sU, hubU.prs),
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
	linkedPull := makePullRequest(
		1, "feat[SPA-10]: linked", strings.Repeat("b", 40), time.Now(), false,
	)
	seedRepo(t, s, home, mainSHA, linkedPull)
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
		s2, reads(t, s2, newFakePullRequests()),
		home2,
		slog.New(slog.NewTextHandler(&logBuf, nil)), wake,
	)
	if _, err := w2.sweep(t.Context()); err == nil {
		t.Error("expected ReadSnapshot error")
	}

	// What zk follows that cannot be read fails the sweep too.
	followErr := errors.New("followed read failed")
	w2.followed = fakeFollowed{err: followErr}
	if _, err := w2.sweep(t.Context()); !errors.Is(err, followErr) {
		t.Error("expected an error reading what zk follows:", err)
	}

	// A read failure inside acquireDiff.
	home3 := t.TempDir()
	s3 := openTestStore(t, home3)
	failing := newFakePullRequests()
	failing.err = errors.New("no such table: pull_requests")
	w3 := NewWorker(
		s3, reads(t, s3, failing),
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

// reads are the reads of a worker on s, as the background service hands
// them.
func reads(t *testing.T, s store.Store, prs PullRequests) Reads {
	t.Helper()
	followed := defaultFollowed(t)
	return Reads{
		PullRequests: prs,
		Issues:       tracker.NewIssuesQuery(s),
		Standings:    polling.NewStandingsQuery("GitHub", followed, s),
		Followed:     followed,
	}
}
