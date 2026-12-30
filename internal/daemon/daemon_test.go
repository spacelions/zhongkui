package daemon

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/polling"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
	"github.com/spacelions/zhongkui/internal/tracker"
)

// hostRouter routes simulated test hosts to their registered handlers and
// delegates every other host (such as httptest.NewServer on loopback) to
// fallback.
type hostRouter struct {
	fallback http.RoundTripper
	handlers sync.Map // map[string]http.Handler
}

func (r *hostRouter) RoundTrip(req *http.Request) (*http.Response, error) {
	v, ok := r.handlers.Load(req.URL.Host)
	if !ok {
		return r.fallback.RoundTrip(req)
	}
	handler, ok := v.(http.Handler)
	if !ok {
		return r.fallback.RoundTrip(req)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	// A handler that gave up as the request did answers nothing.
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	return rec.Result(), nil
}

var (
	router  *hostRouter
	hostSeq atomic.Uint64
)

// TestMain puts the fake security, gh and launchctl first on PATH, sets up a
// shared work folder and token, logs the fake gh in to every host, and
// installs a single thread-safe host router on http.DefaultTransport so tests
// can run in parallel.
func TestMain(m *testing.M) {
	os.Exit(testutil.WithFakes(func() int {
		work, err := os.MkdirTemp("", "zk-daemon-work-")
		if err != nil {
			_, _ = fmt.Fprintln(os.Stderr, "setting up daemon tests:", err)
			return 1
		}
		defer func() {
			if err := os.RemoveAll(work); err != nil {
				_, _ = fmt.Fprintln(os.Stderr, "cleaning up daemon tests:", err)
			}
		}()
		err = os.Setenv("WORK", work)
		if err == nil {
			err = os.Setenv("GITHUB_TOKEN", "token-for-tests")
		}
		// The service's GitHub client never reads GITHUB_TOKEN: it asks gh,
		// which is logged in to every host of these tests.
		if err == nil {
			err = os.Setenv("FAKE_GH_HOSTS", "*")
		}
		if err == nil {
			err = os.Setenv("FAKE_GH_TOKEN", "token-for-tests")
		}
		if err != nil {
			_, _ = fmt.Fprintln(os.Stderr, "setting up daemon tests:", err)
			return 1
		}
		usual := http.DefaultTransport
		router = &hostRouter{fallback: usual}
		http.DefaultTransport = router
		defer func() { http.DefaultTransport = usual }()
		return m.Run()
	}))
}

type fakeFollowed struct {
	mu      sync.Mutex
	entries follow.List
	err     error
}

func (f *fakeFollowed) Now(context.Context) (follow.List, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return slices.Clone(f.entries), nil
}

func (f *fakeFollowed) add(entry follow.Entry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = append(f.entries, entry)
}

func mustEntry(t *testing.T, repository, project, name string) follow.Entry {
	t.Helper()
	entry, err := follow.NewEntry(repository, project, name)
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

func defaultFollowed(t *testing.T) *fakeFollowed {
	t.Helper()
	return &fakeFollowed{
		entries: follow.List{mustEntry(t, "o/r", "p", "one")},
	}
}

// The answers of a Linear and a GitHub that have nothing.
const (
	noIssues = `{"data":{"list":{"pageInfo":{},"nodes":[]}}}`
	noMarks  = `{"data":{"repository":{` +
		`"open":{"pageInfo":{},"nodes":[]},` +
		`"recent":{"pageInfo":{},"nodes":[]}}}}`
)

// issue is an answer with one issue, whose ID is id.
func issue(id string) string {
	return `{"data":{"list":{"pageInfo":{},"nodes":[{"id":"` + id +
		`","identifier":"SPA-1","project":{"id":"p","name":"one"}}]}}}`
}

// opened returns the store in home.
func opened(t *testing.T, home string) store.Store {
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

// apply makes each statement on the database in home, past the store.
func apply(t *testing.T, home string, statements ...string) {
	t.Helper()
	s := store.New(home)
	err := s.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(home, "Library",
		"Application Support", "zk", "zk.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range statements {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(db.Close(), s.Close()); err != nil {
		t.Fatal(err)
	}
}

// record is the record of a poll, as polling keeps it in the table state.
type record struct {
	Service       time.Time            `json:"service"`
	Following     []recordFollowed     `json:"following"`
	Asked         time.Time            `json:"asked"`
	Failure       string               `json:"failure"`
	Until         time.Time            `json:"until"`
	FollowedSince map[string]time.Time `json:"followedSince,omitempty"`
}

// recordFollowed is what a record keeps of each repository and project that
// zk follows, as polling keeps it.
type recordFollowed struct {
	Repository string `json:"repository"`
	Project    string `json:"project"`
	Name       string `json:"name"`
}

// recordOf returns the record in the row name of the database in home, past
// the store, or a zero one when there is none.
func recordOf(t *testing.T, home, name string) record {
	t.Helper()
	var r record
	for _, text := range column(t, home,
		`select value from state where name = '`+name+`'`) {
		if err := json.Unmarshal([]byte(text), &r); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

// fakeTracker satisfies polling.Tracker without importing the adapter.
type fakeTracker struct {
	run func(context.Context, tracker.Poll) (*tracker.Failure, error)
}

func (f fakeTracker) Run(
	ctx context.Context, poll tracker.Poll,
) (*tracker.Failure, error) {
	return f.run(ctx, poll)
}

// sqlIssues reads stored issues from home for daemon tests without importing
// the concrete tracker adapter.
type sqlIssues struct{ home string }

func (q sqlIssues) All(
	ctx context.Context, projects []string,
) ([]tracker.Issue, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	dbPath := filepath.Join(q.home, "Library",
		"Application Support", "zk", "zk.db")
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dbPath, err)
	}
	defer func() { _ = db.Close() }()
	placeholders := strings.Repeat("?,", len(projects)-1) + "?"
	args := make([]any, len(projects))
	for i, p := range projects {
		args[i] = p
	}
	rows, err := db.QueryContext(ctx,
		"select issue from issues where project in ("+placeholders+
			") order by id", args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dbPath, err)
	}
	defer func() { _ = rows.Close() }()
	var all []tracker.Issue
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("%s: %w", dbPath, err)
		}
		var item struct {
			Identifier string `json:"identifier"`
			Title      string `json:"title"`
		}
		if err := json.Unmarshal([]byte(raw), &item); err != nil {
			return nil, fmt.Errorf("%s: a stored JSON text: %w", dbPath, err)
		}
		all = append(all, tracker.Issue{
			Identifier: item.Identifier, Title: item.Title,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", dbPath, err)
	}
	return all, nil
}

// execIssueSQL executes statement on home's zk.db and wraps errors with zk.db.
func execIssueSQL(
	ctx context.Context, home, query string, args ...any,
) error {
	dbPath := filepath.Join(home, "Library",
		"Application Support", "zk", "zk.db")
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return fmt.Errorf("%s: %w", dbPath, err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("%s: %w", dbPath, err)
	}
	return nil
}

// titles returns the title of each issue of the followed projects in home.
func titles(t *testing.T, home string) []string {
	t.Helper()
	issues, err := sqlIssues{home: home}.All(t.Context(), []string{"p"})
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, i := range issues {
		all = append(all, i.Title)
	}
	return all
}

// onHome returns a flow on home that asks nothing.
func onHome(home string) Flow {
	return New(Options{Home: home, Store: store.New(home)})
}

// served returns a flow on home whose tracker uses onTracker and whose GitHub
// uses onGitHub.
func served(
	t *testing.T, home string, followed *fakeFollowed,
	onTracker func(context.Context, tracker.Poll) (*tracker.Failure, error),
	onGitHub http.Handler,
) Flow {
	t.Helper()
	hub := httptest.NewServer(onGitHub)
	t.Cleanup(hub.Close)
	s := store.New(home)
	return New(Options{
		Tracker: polling.NewTracker(
			fakeTracker{run: onTracker}, "Linear", followed, s,
		),
		Forge: polling.NewForge(
			forge.NewPollCommand(hub.URL, s), followed, s,
		),
		Issues:       sqlIssues{home: home},
		PullRequests: forge.NewPullRequestsQuery(s),
		Standings:    polling.NewStandingsQuery("Linear", followed, s),
		Followed:     followed,
		Store:        s, Version: "v1", Home: home,
	})
}

// ran is a service that a test runs.
type ran struct {
	log  bytes.Buffer
	stop context.CancelFunc
	done chan error
}

// start runs f until the test stops it.
func start(t *testing.T, f Flow) *ran {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	r := &ran{stop: cancel, done: make(chan error, 1)}
	go func() { r.done <- f.Run(ctx, &r.log) }()
	return r
}

// ends stops the service and returns what Run did.
func (r *ran) ends() error {
	r.stop()
	return <-r.done
}

// fails waits for Run to end by itself.
func (r *ran) fails(t *testing.T) error {
	t.Helper()
	select {
	case err := <-r.done:
		return err
	case <-time.After(20 * time.Second):
		t.Fatal("the service still runs")
		return nil
	}
}

// TestDatabaseFails checks that a database that fails ends the service, with a
// line in its log, whether it is broken when the service reads it or once an
// outside service has answered, and that nothing of an answer that cannot be
// written is.
func TestDatabaseFails(t *testing.T) {
	t.Parallel()
	stored := `insert into issues values ('a', 'SPA-1', 'p', '', '{"id":"a"}')`
	for name, c := range map[string]struct {
		before, meanwhile string
		answer            string
		followedErr       error
	}{
		"a broken followed list": {
			followedErr: errors.New(`zk.db: followed repository "bad name"`),
		},
		"a broken issue": {
			before: `insert into issues values ('b', 'SPA-2', 'p', '', 'no JSON')`,
		},
		"a broken pull request": {
			before: `insert into pull_requests values ('o/r', 1, '', 'no JSON')`,
		},
		"a broken state": {
			before: `insert into state values ('linear', 'not JSON')`,
		},
		"no table to write": {
			before: stored, meanwhile: `drop table issues`, answer: issue("a"),
		},
		// The reads work, and the write of the answer does not.
		"a write that is refused": {
			before: stored, meanwhile: `create trigger if not exists broken
				before update on issues begin select raise(abort, 'no'); end`,
			answer: issue("a"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			if c.before != "" {
				apply(t, home, c.before)
			} else {
				apply(t, home)
			}
			followed := defaultFollowed(t)
			if c.followedErr != nil {
				followed = &fakeFollowed{err: c.followedErr}
			}
			f := served(t, home, followed,
				func(ctx context.Context, poll tracker.Poll) (
					*tracker.Failure, error,
				) {
					if _, err := (sqlIssues{home: home}).All(
						ctx, poll.Projects,
					); err != nil {
						return nil, err
					}
					if c.meanwhile != "" {
						apply(t, home, c.meanwhile)
					}
					if c.answer != "" {
						err := execIssueSQL(ctx, home,
							`update issues set issue = ? where id = 'a'`,
							c.answer)
						return nil, err
					}
					return nil, nil
				},
				testutil.NewFakeAPI(200, noMarks))
			r := start(t, f)
			err := r.fails(t)
			if err == nil || !strings.Contains(err.Error(), "zk.db") ||
				!strings.Contains(r.log.String(), "zk's database failed") {
				t.Error(err, r.log.String())
			}
		})
	}
}

// TestRunCannotStart checks the errors before the service asks anything: a
// home that is not one, a lock that another holds, and a database that takes
// no write.
func TestRunCannotStart(t *testing.T) {
	t.Parallel()
	err := New(Options{Store: store.New("")}).Run(t.Context(), io.Discard)
	if err == nil || !strings.HasPrefix(err.Error(), "HOME is not set") {
		t.Error(err)
	}
	home := t.TempDir()
	apply(t, home, `drop table state`)
	var log bytes.Buffer
	err = onHome(home).Run(t.Context(), &log)
	if err == nil || !strings.Contains(log.String(), "zk's database failed") {
		t.Error(err, log.String())
	}
	lock := filepath.Join(home,
		"Library", "Application Support", "zk", "service.lock")
	err = os.Remove(lock)
	if err == nil {
		err = os.Mkdir(lock, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	err = onHome(home).Run(t.Context(), &log)
	if err == nil {
		t.Error("ran without its lock")
	}
}

// TestRunStopped checks that the service writes that it runs, that a poll that
// is cut off as it stops writes and logs nothing, and that stopping is not an
// error.
func TestRunStopped(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	apply(t, home)
	asked := make(chan struct{}, 1)
	hang := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			t.Error(err)
		}
		select {
		case asked <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	})
	hangTracker := func(ctx context.Context, _ tracker.Poll) (
		*tracker.Failure, error,
	) {
		select {
		case asked <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	f := served(t, home, defaultFollowed(t), hangTracker, hang)
	r := start(t, f)
	<-asked
	if err := r.ends(); err != nil || r.log.Len() != 0 {
		t.Error(err, r.log.String())
	}
	state, err := store.ReadState(t.Context(), opened(t, home))
	lin, hub := recordOf(t, home, "linear"), recordOf(t, home, "github")
	if err != nil || state.Service.PID != os.Getpid() ||
		state.Service.Version != "v1" || state.Service.Started.IsZero() ||
		!lin.Service.IsZero() || !hub.Service.IsZero() {
		t.Error(state, lin, hub, err)
	}
}

// trackerTimes records when each fake tracker poll happens on the test clock.
type trackerTimes struct {
	mu   sync.Mutex
	at   []time.Time
	then func(context.Context, tracker.Poll) (*tracker.Failure, error)
}

func (n *trackerTimes) run(
	ctx context.Context, poll tracker.Poll,
) (*tracker.Failure, error) {
	n.mu.Lock()
	n.at = append(n.at, time.Now())
	n.mu.Unlock()
	if n.then != nil {
		return n.then(ctx, poll)
	}
	return nil, nil
}

func (n *trackerTimes) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.at)
}

func (n *trackerTimes) since(from time.Time) []time.Duration {
	n.mu.Lock()
	defer n.mu.Unlock()
	after := make([]time.Duration, 0, len(n.at))
	for _, at := range n.at {
		after = append(after, at.Sub(from))
	}
	return after
}

func (n *trackerTimes) apart(count int, interval time.Duration) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for i := 1; i < len(n.at); i++ {
		if n.at[i].Sub(n.at[i-1]) != interval {
			return false
		}
	}
	return len(n.at) == count
}

// web holds the handlers for a test whose clock is simulated, without a
// network, which would hold that clock still.
type web struct {
	linear func(context.Context, tracker.Poll) (*tracker.Failure, error)
	github http.Handler
}

// simulated returns a flow on a new home that follows one project, whose
// GitHub requests go to w.github through a unique host on the shared router.
func simulated(t *testing.T, w web) (Flow, string, *fakeFollowed) {
	t.Helper()
	id := strconv.FormatUint(hostSeq.Add(1), 10)
	hubHost := "hub-" + id + ".test"
	router.handlers.Store(hubHost, w.github)
	t.Cleanup(func() {
		router.handlers.Delete(hubHost)
	})
	home := t.TempDir()
	apply(t, home)
	s := store.New(home)
	followed := defaultFollowed(t)
	return New(Options{
		Tracker: polling.NewTracker(
			fakeTracker{run: w.linear}, "Linear", followed, s,
		),
		Forge: polling.NewForge(
			forge.NewPollCommand("http://"+hubHost, s), followed, s,
		),
		Issues:       sqlIssues{home: home},
		PullRequests: forge.NewPullRequestsQuery(s),
		Standings:    polling.NewStandingsQuery("Linear", followed, s),
		Followed:     followed,
		Store:        s,
		Version:      "v1", Home: home,
	}), home, followed
}

// runFor runs f for this long on the test's simulated clock, and returns what
// Run did.
func runFor(t *testing.T, f Flow, long time.Duration) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), long)
	defer cancel()
	return f.Run(ctx, io.Discard)
}

// until waits for the test's simulated clock to move on this far.
func until(long time.Duration) {
	<-time.After(long)
}

// times notes when each request came, on the clock of the test.
type times struct {
	mu       sync.Mutex
	at       []time.Time
	then     http.Handler
	onRecord func(count int)
}

func (n *times) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n.mu.Lock()
	n.at = append(n.at, time.Now())
	count := len(n.at)
	onRecord := n.onRecord
	n.mu.Unlock()
	n.then.ServeHTTP(w, r)
	if onRecord != nil {
		onRecord(count)
	}
}

// count returns how many requests came.
func (n *times) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.at)
}

// recorded returns a snapshot of the recorded request times.
func (n *times) recorded() []time.Time {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.at)
}

// apart reports whether count requests came, each an interval after the one
// before.
func (n *times) apart(count int, interval time.Duration) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for i := 1; i < len(n.at); i++ {
		if n.at[i].Sub(n.at[i-1]) != interval {
			return false
		}
	}
	return len(n.at) == count
}

// TestHowOften checks that in an hour Linear is asked every 2 minutes and
// GitHub every minute.
func TestHowOften(t *testing.T) {
	t.Parallel()
	lin := &trackerTimes{}
	hub := &times{then: testutil.NewFakeAPI(200, noMarks)}
	f, _, _ := simulated(t, web{lin.run, hub})
	synctest.Test(t, func(t *testing.T) {
		if err := runFor(t, f, time.Hour-time.Second/2); err != nil {
			t.Error(err)
		}
	})
	if !lin.apart(30, 2*time.Minute) || !hub.apart(60, time.Minute) {
		t.Error("in an hour:", lin.count(), "of Linear and", hub.count(),
			"of GitHub")
	}
}

// TestOneHangs checks that an outside service that does not answer does not
// hold up the other.
func TestOneHangs(t *testing.T) {
	t.Parallel()
	hang := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	hangTracker := func(ctx context.Context, _ tracker.Poll) (
		*tracker.Failure, error,
	) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	for name, c := range map[string]struct {
		hangs    string
		count    int
		interval time.Duration
	}{
		"Linear hangs": {"linear", 60, time.Minute},
		"GitHub hangs": {"github", 30, 2 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if c.hangs == "linear" {
				answers := &times{then: testutil.NewFakeAPI(200, noMarks)}
				f, _, _ := simulated(t, web{linear: hangTracker, github: answers})
				synctest.Test(t, func(t *testing.T) {
					if err := runFor(t, f, time.Hour-time.Second/2); err != nil {
						t.Error(err)
					}
				})
				if !answers.apart(c.count, c.interval) {
					t.Error("in an hour:", answers.count())
				}
				return
			}
			answers := &trackerTimes{}
			f, _, _ := simulated(t, web{linear: answers.run, github: hang})
			synctest.Test(t, func(t *testing.T) {
				if err := runFor(t, f, time.Hour-time.Second/2); err != nil {
					t.Error(err)
				}
			})
			if !answers.apart(c.count, c.interval) {
				t.Error("in an hour:", answers.count())
			}
		})
	}
}

// TestToldToWait checks that a server that says to wait half an hour is not
// asked before then, even when what zk follows changes, and that the poll then
// names the new list and keeps the failure.
func TestToldToWait(t *testing.T) {
	t.Parallel()
	var first atomic.Bool
	first.Store(true)
	lin := &trackerTimes{then: func(context.Context, tracker.Poll) (
		*tracker.Failure, error,
	) {
		if first.CompareAndSwap(true, false) {
			return &tracker.Failure{
				Reason:  "slow down",
				Until:   time.Now().Add(30 * time.Minute),
				BackOff: true,
			}, nil
		}
		return nil, nil
	}}
	f, home, followed := simulated(t, web{lin.run, testutil.NewFakeAPI(200, noMarks)})
	synctest.Test(t, func(t *testing.T) {
		from := time.Now()
		r := start(t, f)
		until(10 * time.Minute)
		followed.add(mustEntry(t, "o/s", "q", "two"))
		until(10 * time.Second)
		poll := recordOf(t, home, "linear")
		if len(poll.Following) != 2 || !poll.Asked.IsZero() ||
			!strings.Contains(poll.Failure, "slow down") ||
			!poll.Until.Equal(from.Add(30*time.Minute)) {
			t.Error(poll)
		}
		until(20 * time.Minute)
		want := []time.Duration{0, 30 * time.Minute}
		if got := lin.since(from); len(got) < 2 ||
			!slices.Equal(got[:2], want) {
			t.Error("asked after", got)
		}
		if err := r.ends(); err != nil {
			t.Error(err)
		}
		log := r.log.String()
		if strings.Count(log, `level=WARN msg="Linear gives no response"`) != 1 ||
			strings.Count(log, `level=INFO msg="Linear responds again"`) != 1 {
			t.Error(log)
		}
	})
}

// TestLongerWaits checks that after a 429 or a 5xx that says no time, each wait
// is twice the one before, up to half an hour, that an answer brings back the
// usual one, and that another failure does not change it.
func TestLongerWaits(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		status int
		waits  []time.Duration
	}{
		"asked too often": {429, []time.Duration{2, 4, 8, 16, 30, 1, 1}},
		"broken":          {502, []time.Duration{2, 4, 8, 16, 30, 1, 1}},
		"refused":         {403, []time.Duration{1, 1, 1, 1, 1, 1, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api := testutil.NewFakeAPI(200, noMarks)
			for range 5 {
				api.RespondOnce(c.status, `{"message":"no"}`)
			}
			hub := &times{then: api}
			noop := func(context.Context, tracker.Poll) (
				*tracker.Failure, error,
			) {
				return nil, nil
			}
			f, _, _ := simulated(t, web{noop, hub})
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Hour)
				defer cancel()
				hub.onRecord = func(count int) {
					if count >= len(c.waits)+1 {
						cancel()
					}
				}
				if err := f.Run(ctx, io.Discard); err != nil {
					t.Error(err)
				}
			})
			at := hub.recorded()
			if len(at) < len(c.waits)+1 {
				t.Fatalf("got %d requests, want at least %d",
					len(at), len(c.waits)+1)
			}
			var waits []time.Duration
			for i := 1; i <= len(c.waits); i++ {
				waits = append(waits, at[i].Sub(at[i-1])/time.Minute)
			}
			if !slices.Equal(waits, c.waits) {
				t.Error("waits in minutes:", waits)
			}
		})
	}
}

// TestStoppedAtHistory checks that a service that stops while a tracker poll
// waits writes nothing, and that the next one notes the change once.
func TestStoppedAtHistory(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	apply(t, home)
	opened(t, home)
	initial := `{"id":"a","identifier":"SPA-1","title":"old",` +
		`"project":{"id":"p"}}`
	updated := `{"id":"a","identifier":"SPA-1","title":"new",` +
		`"project":{"id":"p"}}`
	stateText, err := json.Marshal(record{FollowedSince: map[string]time.Time{
		"p": time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}})
	if err != nil {
		t.Fatal(err)
	}
	apply(t, home,
		`insert into issues values ('a', 'SPA-1', 'p', '', '`+initial+`')`,
		`insert or replace into state values ('linear', '`+
			string(stateText)+`')`)
	asked := make(chan struct{}, 1)
	var hang atomic.Bool
	hang.Store(true)
	lin := func(ctx context.Context, _ tracker.Poll) (*tracker.Failure, error) {
		if hang.Load() {
			asked <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		}
		cur := titles(t, home)
		if slices.Equal(cur, []string{"new"}) {
			return nil, nil
		}
		if err := execIssueSQL(ctx, home,
			`update issues set issue = ? where id = 'a'`, updated); err != nil {
			return nil, err
		}
		err := execIssueSQL(ctx, home,
			`insert into changes (service, item, kind, old_value, new_value,`+
				` who, through_program, happened, noticed, link)`+
				` values ('linear', 'a', 'title', 'old', 'new', '', 0,`+
				` '', '', '')`)
		return nil, err
	}
	f := served(t, home, defaultFollowed(t), lin, testutil.NewFakeAPI(200, noMarks))
	r := start(t, f)
	<-asked
	err = r.ends()
	if got := column(t, home, `select kind from changes`); err != nil ||
		len(got) != 0 || !slices.Equal(titles(t, home), []string{"old"}) {
		t.Fatal("written:", got, err)
	}
	hang.Store(false)
	for range 2 {
		began := time.Now().Round(0)
		r = start(t, f)
		// Until this service has written a poll of its own.
		for deadline := began.Add(20 * time.Second); ; {
			if time.Now().After(deadline) {
				t.Fatal("no poll")
			}
			if recordOf(t, home, "linear").Service.After(began) {
				break
			}
			<-time.After(10 * time.Millisecond)
		}
		if err := r.ends(); err != nil {
			t.Fatal(err)
		}
	}
	got := column(t, home, `select kind || ' ' || new_value from changes`)
	if !slices.Equal(got, []string{"title new"}) {
		t.Error(got)
	}
}
