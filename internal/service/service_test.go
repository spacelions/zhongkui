package service

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
)

// TestMain puts the fake security, gh and launchctl first on PATH before any
// test runs, so none can read the machine's own keys or login.
func TestMain(m *testing.M) {
	os.Exit(testutil.RunWithFakes(m))
}

// following is a stored row that follows project p.
const following = `insert into following values ('o/r', 'p', 'one')`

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
	s, err := store.Open(t.Context(), home)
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
	s, err := store.Open(t.Context(), home) // makes the database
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

// keyed gives the fake keychain a Linear key, and GitHub a token that is a fake
// one, so no test runs a login tool.
func keyed(t *testing.T) {
	t.Helper()
	work := t.TempDir()
	t.Setenv("WORK", work)
	t.Setenv("GITHUB_TOKEN", "token-for-tests")
	keychain := filepath.Join(work, "keychain")
	err := os.Mkdir(keychain, 0o700)
	if err == nil {
		err = os.WriteFile(filepath.Join(keychain, "zk:linear"),
			[]byte("lin_api_fake_unit\n"), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// served returns a flow on home whose Linear and GitHub are these handlers.
func served(
	t *testing.T, home string, onLinear, onGitHub http.Handler,
) Flow {
	t.Helper()
	keyed(t)
	lin := httptest.NewServer(onLinear)
	t.Cleanup(lin.Close)
	hub := httptest.NewServer(onGitHub)
	t.Cleanup(hub.Close)
	return New(Options{
		Linear: linear.New(lin.URL), GitHub: github.New(hub.URL),
		Version: "v1", Home: home,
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
	stored := `insert into issues values ('a', 'SPA-1', 'p', '', '{"id":"a"}')`
	for name, c := range map[string]struct {
		before, meanwhile string
		answer            string
	}{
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
			home := t.TempDir()
			apply(t, home, following)
			if c.before != "" {
				apply(t, home, c.before)
			}
			f := served(t, home, http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) {
					if c.meanwhile != "" {
						apply(t, home, c.meanwhile)
					}
					_, _ = io.WriteString(w, c.answer)
				},
			), testutil.NewFakeAPI(200, noMarks))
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
	err := New(Options{}).Run(t.Context(), io.Discard)
	if err == nil || !strings.HasPrefix(err.Error(), "HOME is not set") {
		t.Error(err)
	}
	home := t.TempDir()
	apply(t, home, `drop table state`)
	var log bytes.Buffer
	err = New(Options{Home: home}).Run(t.Context(), &log)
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
	if err := New(Options{Home: home}).Run(t.Context(), &log); err == nil {
		t.Error("ran without its lock")
	}
}

// TestRunStopped checks that the service writes that it runs, that a look that
// is cut off as it stops writes and logs nothing, and that stopping is not an
// error.
func TestRunStopped(t *testing.T) {
	home := t.TempDir()
	apply(t, home, following)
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
	f := served(t, home, hang, hang)
	r := start(t, f)
	<-asked
	if err := r.ends(); err != nil || r.log.Len() != 0 {
		t.Error(err, r.log.String())
	}
	state, err := store.ReadState(t.Context(), opened(t, home))
	if err != nil || state.Service.PID != os.Getpid() ||
		state.Service.Version != "v1" || state.Service.Started.IsZero() ||
		!state.Linear.Service.IsZero() || !state.GitHub.Service.IsZero() {
		t.Error(state, err)
	}
}

// web answers the requests of a test whose clock is simulated, without a
// network, which would hold that clock still.
type web struct {
	linear, github http.Handler
}

func (w web) RoundTrip(req *http.Request) (*http.Response, error) {
	handler := w.linear
	if req.URL.Host == "hub.test" {
		handler = w.github
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	// A handler that gave up as the request did answers nothing.
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	return rec.Result(), nil
}

// simulated returns a flow on a new home that follows one project, whose
// requests go to w.
func simulated(t *testing.T, w web) (Flow, string) {
	t.Helper()
	keyed(t)
	usual := http.DefaultTransport
	http.DefaultTransport = w
	t.Cleanup(func() { http.DefaultTransport = usual })
	home := t.TempDir()
	apply(t, home, following)
	return New(Options{
		Linear:  linear.New("http://linear.test"),
		GitHub:  github.New("http://hub.test"),
		Version: "v1", Home: home,
	}), home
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
	at   []time.Time
	then http.Handler
}

func (n *times) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n.at = append(n.at, time.Now())
	n.then.ServeHTTP(w, r)
}

// since returns how long after from each request came.
func (n *times) since(from time.Time) []time.Duration {
	var after []time.Duration
	for _, at := range n.at {
		after = append(after, at.Sub(from))
	}
	return after
}

// apart reports whether count requests came, each an interval after the one
// before.
func (n *times) apart(count int, interval time.Duration) bool {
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
	lin := &times{then: testutil.NewFakeAPI(200, noIssues)}
	hub := &times{then: testutil.NewFakeAPI(200, noMarks)}
	f, _ := simulated(t, web{lin, hub})
	synctest.Test(t, func(t *testing.T) {
		if err := runFor(t, f, time.Hour-time.Second/2); err != nil {
			t.Error(err)
		}
	})
	if !lin.apart(30, 2*time.Minute) || !hub.apart(60, time.Minute) {
		t.Error("in an hour:", len(lin.at), "of Linear and", len(hub.at),
			"of GitHub")
	}
}

// TestOneHangs checks that an outside service that does not answer does not
// hold up the other.
func TestOneHangs(t *testing.T) {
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
			answers := &times{then: testutil.NewFakeAPI(200, noMarks)}
			w := web{linear: hang, github: answers}
			if c.hangs == "github" {
				answers.then = testutil.NewFakeAPI(200, noIssues)
				w = web{linear: answers, github: hang}
			}
			f, _ := simulated(t, w)
			synctest.Test(t, func(t *testing.T) {
				if err := runFor(t, f, time.Hour-time.Second/2); err != nil {
					t.Error(err)
				}
			})
			if !answers.apart(c.count, c.interval) {
				t.Error("in an hour:", len(answers.at))
			}
		})
	}
}

// TestToldToWait checks that a server that says to wait half an hour is not
// asked before then, even when what zk follows changes, and that the look then
// names the new list and keeps the failure.
func TestToldToWait(t *testing.T) {
	api := testutil.NewFakeAPI(200, noIssues)
	api.RespondOnce(429, `{"errors":[{"message":"slow down"}]}`)
	lin := &times{then: http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "1800")
			api.ServeHTTP(w, r)
		},
	)}
	f, home := simulated(t, web{lin, testutil.NewFakeAPI(200, noMarks)})
	synctest.Test(t, func(t *testing.T) {
		from := time.Now()
		r := start(t, f)
		until(10 * time.Minute)
		apply(t, home, `insert into following values ('o/s', 'q', 'two')`)
		until(10 * time.Second)
		state, err := store.ReadState(t.Context(), opened(t, home))
		look := state.Linear
		if err != nil || len(look.Following) != 2 || !look.Asked.IsZero() ||
			!strings.Contains(look.Failure, "slow down") ||
			!look.Until.Equal(from.Add(30*time.Minute)) {
			t.Error(look, err)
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
		if strings.Count(log, `level=WARN msg="Linear gives no answer"`) != 1 ||
			strings.Count(log, `level=INFO msg="Linear answers again"`) != 1 {
			t.Error(log)
		}
	})
}

// TestLongerWaits checks that after a 429 or a 5xx that says no time, each wait
// is twice the one before, up to half an hour, that an answer brings back the
// usual one, and that another failure does not change it.
func TestLongerWaits(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		waits  []time.Duration
	}{
		"asked too often": {429, []time.Duration{2, 4, 8, 16, 30, 1, 1}},
		"broken":          {502, []time.Duration{2, 4, 8, 16, 30, 1, 1}},
		"refused":         {403, []time.Duration{1, 1, 1, 1, 1, 1, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			api := testutil.NewFakeAPI(200, noMarks)
			for range 5 {
				api.RespondOnce(c.status, `{"message":"no"}`)
			}
			hub := &times{then: api}
			f, _ := simulated(t, web{testutil.NewFakeAPI(200, noIssues), hub})
			synctest.Test(t, func(t *testing.T) {
				if err := runFor(t, f, 2*time.Hour); err != nil {
					t.Error(err)
				}
			})
			var waits []time.Duration
			for i := 1; i <= len(c.waits); i++ {
				waits = append(waits, hub.at[i].Sub(hub.at[i-1])/time.Minute)
			}
			if !slices.Equal(waits, c.waits) {
				t.Error("waits in minutes:", waits)
			}
		})
	}
}

// turned is a loop whose outside service is a function, for one turn at a time.
func turned(
	t *testing.T, started time.Time, answer func() got,
) (*loop, *int, *bytes.Buffer) {
	t.Helper()
	home := t.TempDir()
	apply(t, home, following)
	var log bytes.Buffer
	asked := new(int)
	side := Flow{}.linearSide()
	side.ask = func(
		context.Context, store.Store, store.Look, store.Look,
	) (got, error) {
		*asked++
		return answer(), nil
	}
	return &loop{
		side: side, store: opened(t, home), started: started,
		log: slog.New(slog.NewTextHandler(&log, nil)),
	}, asked, &log
}

// TestWhenToLook checks which last looks make a loop look again.
func TestWhenToLook(t *testing.T) {
	started := time.Now().Round(0)
	one := []store.Followed{{Repository: "o/r", Project: "p", Name: "one"}}
	other := func(change func(*store.Followed)) []store.Followed {
		f := one[0]
		change(&f)
		return []store.Followed{f}
	}
	now := time.Now()
	for name, c := range map[string]struct {
		last  store.Look
		looks int
	}{
		"just looked": {
			store.Look{Service: started, Following: one, Asked: now}, 0,
		},
		"an earlier service": {
			store.Look{
				Service: started.Add(-time.Hour), Following: one,
				Asked: now,
			}, 1,
		},
		"another repository": {store.Look{
			Service: started, Asked: now,
			Following: other(func(f *store.Followed) { f.Repository = "o/s" }),
		}, 1},
		"another project": {store.Look{
			Service: started, Asked: now,
			Following: other(func(f *store.Followed) { f.Project = "q" }),
		}, 1},
		"two minutes ago": {store.Look{
			Service: started, Following: one, Asked: now.Add(-2 * time.Minute),
		}, 1},
		"in the future": {store.Look{
			Service: started, Following: one, Asked: now.Add(time.Hour),
		}, 1},
	} {
		l, asked, _ := turned(t, started, func() got { return got{} })
		err := l.store.KeepLook(t.Context(), store.Linear, c.last)
		if err == nil {
			err = l.turn(t.Context())
		}
		if err != nil || *asked != c.looks {
			t.Error(name, *asked, err)
		}
	}
}

// TestNothingFollowed checks that with nothing to follow a loop asks nothing,
// and, once no wait lasts, writes a look without a failure that keeps when the
// last answer was.
func TestNothingFollowed(t *testing.T) {
	answered := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	until := answered.Add(time.Hour)
	started := time.Now().Round(0)
	l, asked, log := turned(t, started, func() got { return got{} })
	ctx := t.Context()
	err := l.store.Unfollow(ctx, "o/r")
	if err == nil {
		err = l.store.KeepLook(ctx, store.Linear, store.Look{
			Failure: "no", Answered: answered, Until: until,
		})
	}
	if err == nil {
		err = l.turn(ctx)
	}
	state, readErr := store.ReadState(ctx, l.store)
	look := state.Linear
	if err != nil || readErr != nil || *asked != 0 || log.Len() != 0 ||
		!look.Service.Equal(started) || look.Failure != "" ||
		look.Asked.IsZero() || !look.Answered.Equal(answered) ||
		!look.Until.Equal(until) {
		t.Error(*asked, look, err, readErr, log.String())
	}
	// Just written, and nothing new: nothing is written.
	if err := l.turn(ctx); err != nil {
		t.Fatal(err)
	}
	again, err := store.ReadState(ctx, l.store)
	if err != nil || !again.Linear.Asked.Equal(look.Asked) {
		t.Error(again.Linear, err)
	}
}

// TestWaitOutlastsTheList checks that while a wait that a server told lasts,
// its failure stays, and that it is a redirect, also when all of what zk
// follows is removed and another added, and that the server is not asked.
func TestWaitOutlastsTheList(t *testing.T) {
	until := time.Now().Add(time.Hour).Round(0)
	started := time.Now().Round(0)
	l, asked, _ := turned(t, started, func() got { return got{} })
	ctx := t.Context()
	err := l.store.KeepLook(ctx, store.Linear,
		store.Look{Failure: "slow down", Redirected: true, Until: until})
	if err == nil {
		err = l.store.Unfollow(ctx, "o/r")
	}
	for _, another := range []bool{false, true} {
		if err == nil && another {
			err = l.store.Follow(ctx, "o/s", []store.Followed{
				{Repository: "o/s", Project: "q", Name: "two"},
			})
		}
		if err == nil {
			err = l.turn(ctx)
		}
		state, readErr := store.ReadState(ctx, l.store)
		look := state.Linear
		if err != nil || readErr != nil || *asked != 0 ||
			look.Failure != "slow down" || !look.Redirected ||
			!look.Until.Equal(until) {
			t.Error(another, *asked, look, err, readErr)
		}
	}
}

// TestFailureKeeps checks that a look without an answer says why, and keeps
// when the last answer came and what had been seen.
func TestFailureKeeps(t *testing.T) {
	answered := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	seen := map[string]string{"a": "b"}
	l, _, log := turned(t, time.Now(), func() got {
		return got{failure: errors.New("no luck")}
	})
	ctx := t.Context()
	err := l.store.KeepLook(ctx, store.Linear,
		store.Look{Answered: answered, Seen: seen})
	if err == nil {
		err = l.turn(ctx)
	}
	state, readErr := store.ReadState(ctx, l.store)
	look := state.Linear
	if err != nil || readErr != nil || look.Failure != "no luck" ||
		!look.Answered.Equal(answered) || look.Seen["a"] != "b" ||
		!look.Until.IsZero() ||
		!strings.Contains(log.String(), `error="no luck"`) {
		t.Error(look, err, readErr, log.String())
	}
}
