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
	"github.com/spacelions/zhongkui/internal/poll"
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
// can run in parallel. When the stand-in supervisor runs this test binary as
// the service, it stands in for it; when holder runs it, it holds the
// service's lock. Both come before the fakes, so that a process that is
// killed leaves none of their folders behind.
func TestMain(m *testing.M) {
	if slices.Equal(os.Args[1:], []string{"dashboard", "run"}) {
		if err := standIn(); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		os.Exit(0)
	}
	if home := os.Getenv(holdIn); home != "" {
		if err := holdLock(home); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		os.Exit(0)
	}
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

type fakeFollowingStore struct {
	mu    sync.Mutex
	items []follow.Followed
	err   error
}

func (f *fakeFollowingStore) Load(context.Context) (follow.List, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return follow.List{}, f.err
	}
	return follow.NewList(f.items)
}

func (f *fakeFollowingStore) add(item follow.Followed) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items = append(f.items, item)
}

func mustFollowed(
	t *testing.T, repository, project, name string,
) follow.Followed {
	t.Helper()
	repo, err := follow.ParseRepository(repository)
	if err != nil {
		t.Fatal(err)
	}
	p, err := follow.NewProject(project, name)
	if err != nil {
		t.Fatal(err)
	}
	item, err := follow.NewFollowed(repo, []follow.Project{p})
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func defaultFollowed(t *testing.T) *fakeFollowingStore {
	t.Helper()
	return &fakeFollowingStore{
		items: []follow.Followed{mustFollowed(t, "o/r", "p", "one")},
	}
}

// The answers of a Linear and a GitHub that have nothing.
const (
	trackerService = "Linear"
	noIssues       = `{"data":{"list":{"pageInfo":{},"nodes":[]}}}`
	noMarks        = `{"data":{"repository":{` +
		`"open":{"pageInfo":{},"nodes":[]},` +
		`"recent":{"pageInfo":{},"nodes":[]}}}}`
)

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

type memPollStore struct {
	mu      sync.Mutex
	tracker poll.Record
	forge   poll.Record
	loadErr error
}

func (m *memPollStore) Load(context.Context) (poll.Records, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loadErr != nil {
		return poll.Records{}, m.loadErr
	}
	return poll.Records{Tracker: m.tracker, Forge: m.forge}, nil
}

func (m *memPollStore) SaveTracker(_ context.Context, r poll.Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tracker = r
	return nil
}

func (m *memPollStore) SaveForge(_ context.Context, r poll.Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.forge = r
	return nil
}

func (m *memPollStore) trackerRecord() poll.Record {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tracker
}

func (m *memPollStore) forgeRecord() poll.Record {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.forge
}

func (m *memPollStore) seedTracker(r poll.Record) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tracker = r
}

type fakeTracker struct {
	url     string
	mu      sync.Mutex
	issues  []tracker.Issue
	changes []string
	pollErr error
	loadErr error
}

func (f *fakeTracker) post(ctx context.Context, body string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(
		ctx, http.MethodPost, f.url+"/graphql", strings.NewReader(body),
	)
	if err != nil {
		return nil, err
	}
	return http.DefaultClient.Do(req)
}

func (f *fakeTracker) run(
	ctx context.Context, _ tracker.Poll,
) (*tracker.Failure, error) {
	f.mu.Lock()
	runErr := f.pollErr
	f.mu.Unlock()
	if runErr != nil {
		return nil, runErr
	}
	resp, err := f.post(ctx, `{"query":"issues("}`)
	if err != nil {
		return &tracker.Failure{Reason: err.Error()}, nil
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return &tracker.Failure{Reason: err.Error()}, nil
	}
	if resp.StatusCode != http.StatusOK {
		var reply struct {
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		_ = json.Unmarshal(data, &reply)
		reason := resp.Status
		if len(reply.Errors) > 0 {
			reason = reply.Errors[0].Message
		}
		var until time.Time
		if secs, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
			until = time.Now().Add(time.Duration(secs) * time.Second)
		}
		return &tracker.Failure{
			Reason: reason, Until: until,
			BackOff: resp.StatusCode == http.StatusTooManyRequests ||
				resp.StatusCode >= http.StatusInternalServerError,
		}, nil
	}
	var reply struct {
		Data struct {
			List struct {
				Nodes []struct {
					ID    string `json:"id"`
					Title string `json:"title"`
				} `json:"nodes"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return &tracker.Failure{Reason: err.Error()}, nil
	}
	if len(reply.Data.List.Nodes) == 0 {
		return nil, nil
	}
	hresp, err := f.post(ctx, `{"query":"history("}`)
	if err != nil {
		return &tracker.Failure{Reason: err.Error()}, nil
	}
	defer func() { _ = hresp.Body.Close() }()
	if _, err := io.ReadAll(hresp.Body); err != nil {
		return &tracker.Failure{Reason: err.Error()}, nil
	}
	if hresp.StatusCode != http.StatusOK {
		return &tracker.Failure{Reason: hresp.Status}, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, n := range reply.Data.List.Nodes {
		changed := len(f.issues) > 0 && f.issues[0].Title() != n.Title
		iss, err := tracker.NewIssue(tracker.IssueFields{ID: n.ID, Title: n.Title})
		if err != nil {
			return nil, err
		}
		f.issues = []tracker.Issue{iss}
		if changed {
			f.changes = append(f.changes, "title "+n.Title)
		}
	}
	return nil, nil
}

func (f *fakeTracker) loadIssues(
	context.Context, []string,
) ([]tracker.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.loadErr != nil {
		return nil, f.loadErr
	}
	return slices.Clone(f.issues), nil
}

func (f *fakeTracker) titles() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var all []string
	for _, i := range f.issues {
		all = append(all, i.Title())
	}
	return all
}

func (f *fakeTracker) recordedChanges() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.changes)
}

// onHome returns a flow on home that asks nothing.
func onHome(home string) Flow {
	return New(Options{
		Home: home, Store: store.New(home),
		Records: standInRecords{home: home},
	})
}

type fakeForge struct {
	url     string
	mu      sync.Mutex
	pollErr error
}

func (f *fakeForge) run(
	ctx context.Context, _ forge.Poll,
) (*forge.Failure, error) {
	f.mu.Lock()
	pollErr := f.pollErr
	f.mu.Unlock()
	if pollErr != nil {
		return nil, pollErr
	}
	req, err := http.NewRequestWithContext(
		ctx, http.MethodPost, f.url+"/graphql",
		strings.NewReader(`{"query":"repository("}`),
	)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return &forge.Failure{Reason: err.Error()}, nil
	}
	defer func() { _ = resp.Body.Close() }()
	_, err = io.ReadAll(resp.Body)
	if err != nil {
		return &forge.Failure{Reason: err.Error()}, nil
	}
	if resp.StatusCode != http.StatusOK {
		var until time.Time
		if secs, convErr := strconv.Atoi(
			resp.Header.Get("Retry-After"),
		); convErr == nil {
			until = time.Now().Add(time.Duration(secs) * time.Second)
		}
		return &forge.Failure{
			Reason: resp.Status, Until: until,
			BackOff: resp.StatusCode == http.StatusTooManyRequests ||
				resp.StatusCode >= http.StatusInternalServerError,
		}, nil
	}
	return nil, nil
}

type emptyPullRequests struct{}

func (emptyPullRequests) Open(
	context.Context, []string,
) ([]forge.PullRequest, error) {
	return nil, nil
}

func (emptyPullRequests) One(
	context.Context, string, int,
) (forge.PullRequest, bool, error) {
	return forge.PullRequest{}, false, nil
}

func (emptyPullRequests) MainBranches(
	context.Context,
) (forge.MainBranches, error) {
	return nil, nil
}

// served returns a flow on home whose Linear and GitHub are these handlers,
// together with its fake poll store, fake tracker, and fake forge.
func served(
	t *testing.T, home string, followed *fakeFollowingStore,
	onLinear, onGitHub http.Handler,
) (Flow, *memPollStore, *fakeTracker, *fakeForge) {
	t.Helper()
	lin := httptest.NewServer(onLinear)
	t.Cleanup(lin.Close)
	hub := httptest.NewServer(onGitHub)
	t.Cleanup(hub.Close)
	s := store.New(home)
	records := standInRecords{home: home}
	polls := &memPollStore{}
	ft := &fakeTracker{url: lin.URL}
	ff := &fakeForge{url: hub.URL}
	return New(Options{
		Tracker: poll.NewTrackerLoop(
			ft.run, followed.Load, polls.Load, polls.SaveTracker, trackerService,
		).Run,
		Forge: poll.NewForgeLoop(
			ff.run, followed.Load, polls.Load, polls.SaveForge, "GitHub",
		).Run,
		Issues:       ft.loadIssues,
		PullRequests: emptyPullRequests{},
		Standings: poll.NewStatus(
			followed.Load, records.started, polls.Load, trackerService,
			"GitHub",
		).Standings,
		Followed: followed.Load,
		Store:    s, Version: "v1", Home: home, Records: records,
	}), polls, ft, ff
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
// line in its log, whether it is broken when the service reads it or when a
// poll or issue load reports a database error.
func TestDatabaseFails(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		followedErr    error
		pollLoadErr    error
		trackerPollErr error
		trackerLoadErr error
		forgePollErr   error
	}{
		"a broken followed list": {
			followedErr: errors.New(`zk.db: followed repository "bad name"`),
		},
		"a write that is refused": {
			trackerPollErr: errors.New("zk.db: read-only database"),
		},
		"a broken issue": {
			trackerLoadErr: errors.New("zk.db: a stored JSON text"),
		},
		"a broken pull request": {
			forgePollErr: errors.New("zk.db: a broken pull request"),
		},
		"a broken state": {
			pollLoadErr: errors.New("zk.db: a stored JSON text: invalid"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			apply(t, home)
			followed := defaultFollowed(t)
			if c.followedErr != nil {
				followed = &fakeFollowingStore{err: c.followedErr}
			}
			f, polls, ft, ff := served(t, home, followed,
				testutil.NewFakeAPI(200, noIssues),
				testutil.NewFakeAPI(200, noMarks))
			polls.loadErr = c.pollLoadErr
			ft.pollErr = c.trackerPollErr
			ft.loadErr = c.trackerLoadErr
			ff.pollErr = c.forgePollErr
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
// home that is not one, a lock that another holds, and a record that is not
// saved.
func TestRunCannotStart(t *testing.T) {
	t.Parallel()
	err := New(Options{
		Store: store.New(""), Records: standInRecords{},
	}).Run(t.Context(), io.Discard)
	if err == nil || !strings.HasPrefix(err.Error(), "HOME is not set") {
		t.Error(err)
	}
	home := t.TempDir()
	apply(t, home)
	var log bytes.Buffer
	refused := onHome(home)
	refused.records = standInRecords{
		home:   home,
		refuse: errors.New("zk.db: the record is refused"),
	}
	err = refused.Run(t.Context(), &log)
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
	f, polls, _, _ := served(t, home, defaultFollowed(t), hang, hang)
	r := start(t, f)
	<-asked
	if err := r.ends(); err != nil || r.log.Len() != 0 {
		t.Error(err, r.log.String())
	}
	record, err := standInRecords{home: home}.Load(t.Context())
	lin, hub := polls.trackerRecord(), polls.forgeRecord()
	if err != nil || record.PID() != os.Getpid() ||
		record.Version() != "v1" || record.Started().IsZero() ||
		!lin.Started.IsZero() || !hub.Started.IsZero() {
		t.Error(record, lin, hub, err)
	}
}

// web holds the handlers for a test whose clock is simulated, without a
// network, which would hold that clock still.
type web struct {
	linear, github http.Handler
}

// simulated returns a flow on a new home that follows one project, whose
// requests go to w through unique hosts on the shared router.
func simulated(t *testing.T, w web) (Flow, *memPollStore, *fakeFollowingStore) {
	t.Helper()
	id := strconv.FormatUint(hostSeq.Add(1), 10)
	linHost := "linear-" + id + ".test"
	hubHost := "hub-" + id + ".test"
	router.handlers.Store(linHost, w.linear)
	router.handlers.Store(hubHost, w.github)
	t.Cleanup(func() {
		router.handlers.Delete(linHost)
		router.handlers.Delete(hubHost)
	})
	home := t.TempDir()
	apply(t, home)
	s := store.New(home)
	records := standInRecords{home: home}
	polls := &memPollStore{}
	followed := defaultFollowed(t)
	ft := &fakeTracker{url: "http://" + linHost}
	ff := &fakeForge{url: "http://" + hubHost}
	return New(Options{
		Tracker: poll.NewTrackerLoop(
			ft.run, followed.Load, polls.Load, polls.SaveTracker, trackerService,
		).Run,
		Forge: poll.NewForgeLoop(
			ff.run, followed.Load, polls.Load, polls.SaveForge, "GitHub",
		).Run,
		Issues:       ft.loadIssues,
		PullRequests: emptyPullRequests{},
		Standings: poll.NewStatus(
			followed.Load, records.started, polls.Load, trackerService,
			"GitHub",
		).Standings,
		Followed: followed.Load,
		Store:    s,
		Version:  "v1", Home: home, Records: records,
	}), polls, followed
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

// since returns how long after from each request came.
func (n *times) since(from time.Time) []time.Duration {
	n.mu.Lock()
	defer n.mu.Unlock()
	after := make([]time.Duration, 0, len(n.at))
	for _, at := range n.at {
		after = append(after, at.Sub(from))
	}
	return after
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
	lin := &times{then: testutil.NewFakeAPI(200, noIssues)}
	hub := &times{then: testutil.NewFakeAPI(200, noMarks)}
	f, _, _ := simulated(t, web{lin, hub})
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
			answers := &times{then: testutil.NewFakeAPI(200, noMarks)}
			w := web{linear: hang, github: answers}
			if c.hangs == "github" {
				answers.then = testutil.NewFakeAPI(200, noIssues)
				w = web{linear: answers, github: hang}
			}
			f, _, _ := simulated(t, w)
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
	api := testutil.NewFakeAPI(200, noIssues)
	api.RespondOnce(429, `{"errors":[{"message":"slow down"}]}`)
	lin := &times{then: http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "1800")
			api.ServeHTTP(w, r)
		},
	)}
	f, polls, followed := simulated(t, web{lin, testutil.NewFakeAPI(200, noMarks)})
	synctest.Test(t, func(t *testing.T) {
		from := time.Now()
		r := start(t, f)
		until(10 * time.Minute)
		followed.add(mustFollowed(t, "o/s", "q", "two"))
		until(10 * time.Second)
		rec := polls.trackerRecord()
		if len(rec.Following) != 2 || !rec.Asked.IsZero() ||
			!strings.Contains(rec.Failure, "slow down") ||
			!rec.Until.Equal(from.Add(30*time.Minute)) {
			t.Error(rec)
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
			f, _, _ := simulated(t, web{testutil.NewFakeAPI(200, noIssues), hub})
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

// TestStoppedAtHistory checks that a service that stops while the history
// question waits for its answer writes nothing, and that the next one notes the
// change once.
func TestStoppedAtHistory(t *testing.T) {
	t.Parallel()
	const (
		titled = `{"data":{"list":{"pageInfo":{},"nodes":[{"id":"a",` +
			`"title":"new","project":{"id":"p","name":"one"}}]}}}`
		silent = `{"data":{"list":{"pageInfo":{},"nodes":[{"id":"a",` +
			`"history":{"nodes":[]}}]}}}`
	)
	home := t.TempDir()
	apply(t, home)
	oldIss, err := tracker.NewIssue(tracker.IssueFields{ID: "a", Title: "old"})
	if err != nil {
		t.Fatal(err)
	}
	asked := make(chan struct{}, 1)
	var hang atomic.Bool
	hang.Store(true)
	lin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		switch {
		case err != nil:
			t.Error(err)
		case !strings.Contains(string(body), "history("):
			_, _ = io.WriteString(w, titled)
		case hang.Load():
			asked <- struct{}{}
			<-r.Context().Done()
		default:
			_, _ = io.WriteString(w, silent)
		}
	})
	followed := defaultFollowed(t)
	f, polls, ft, _ := served(t, home, followed, lin, testutil.NewFakeAPI(200, noMarks))
	ft.issues = []tracker.Issue{oldIss}
	polls.seedTracker(poll.Record{FollowedSince: map[string]time.Time{
		"p": time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}})
	r := start(t, f)
	<-asked
	err = r.ends()
	if got := ft.recordedChanges(); err != nil ||
		len(got) != 0 || !slices.Equal(ft.titles(), []string{"old"}) {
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
			if polls.trackerRecord().Started.After(began) {
				break
			}
			<-time.After(10 * time.Millisecond)
		}
		if err := r.ends(); err != nil {
			t.Fatal(err)
		}
	}
	if got := ft.recordedChanges(); !slices.Equal(got, []string{"title new"}) {
		t.Error(got)
	}
}
