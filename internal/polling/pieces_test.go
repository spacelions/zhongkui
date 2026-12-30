package polling

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/polling/internal/schedule"
	"github.com/spacelions/zhongkui/internal/polling/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
	"github.com/spacelions/zhongkui/internal/tracker"
)

// TestMain puts the fake security, gh and launchctl first on PATH before any
// test runs, so none can read the machine's own keys or login.
func TestMain(m *testing.M) {
	os.Exit(testutil.RunWithFakes(m))
}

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
	entry, err := follow.NewEntry("o/r", "p", "one")
	if err != nil {
		t.Fatal(err)
	}
	return fakeFollowed{list: follow.List{entry}}
}

const noIssues = `{"data":{"list":{"pageInfo":{},"nodes":[]}}}`

// linearAsking and gitHubAsking are what a first poll of these tests asks
// with: about the followed project p, or the followed repository o/r.
var (
	linearAsking = schedule.Asking{
		Names: []string{"p"}, From: map[string]time.Time{},
	}
	gitHubAsking = schedule.Asking{
		Names: []string{"o/r"}, From: map[string]time.Time{},
	}
)

type fakeForgePoller struct {
	fn func(ctx context.Context, poll forge.Poll) (*forge.Failure, error)
}

func (f fakeForgePoller) Poll(
	ctx context.Context, poll forge.Poll,
) (*forge.Failure, error) {
	if f.fn == nil {
		return nil, nil
	}
	return f.fn(ctx, poll)
}

// issues is an answer of Linear's with these issues of project p, each as its
// ID, its identifier and what else Linear says of it.
func issues(each ...[3]string) string {
	nodes := make([]string, 0, len(each))
	for _, i := range each {
		nodes = append(nodes, `{"id":"`+i[0]+`","identifier":"`+i[1]+
			`","project":{"id":"p","name":"one"}`+i[2]+`}`)
	}
	return `{"data":{"list":{"pageInfo":{},"nodes":[` +
		strings.Join(nodes, ",") + `]}}}`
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

// column returns the one column of what query selects from the database in
// home.
func column(t *testing.T, home, query string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(home, "Library",
		"Application Support", "zk", "zk.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	rows, err := db.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			t.Fatal(err)
		}
		all = append(all, value)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return all
}

// unitKey is the Linear key of these tests.
func unitKey(context.Context) (string, error) {
	return "lin_api_fake_unit", nil
}

// servedLinear returns the Linear part's poll backed by onLinear.
func servedLinear(
	t *testing.T, s store.Store, onLinear http.Handler,
) tracker.PollCommand {
	t.Helper()
	lin := httptest.NewServer(onLinear)
	t.Cleanup(lin.Close)
	return tracker.NewPollCommand(lin.URL, unitKey, s)
}

// TestAskLinear checks that a poll of Linear asks for the changes since the
// time it is given, about the followed projects, and keeps what it brings,
// and that without a response it has its reason and nothing to keep.
func TestAskLinear(t *testing.T) {
	home := t.TempDir()
	apply(t, home)
	s := opened(t, home)
	api := testutil.NewFakeAPI(500, "{}")
	lin := servedLinear(t, s, api)
	// A first poll keeps SPA-1, SPA-2 and SPA-3 of p, all open.
	api.RespondOnce(200, issues(
		[3]string{"a", "SPA-1"}, [3]string{"b", "SPA-2"},
		[3]string{"c", "SPA-3"},
	))
	keptLinear(t, lin, linearAsking)
	if open := openIssues(t, s); !slices.Equal(
		open, []string{"SPA-1", "SPA-2", "SPA-3"},
	) {
		t.Fatal("kept by the first poll:", open)
	}
	api.Take()
	// Now SPA-3 changed, SPA-1 is finished, and Linear has no SPA-2.
	api.RespondOnce(200, issues([3]string{"c", "SPA-3"}))
	api.RespondOnce(200, issues(
		[3]string{"a", "SPA-1", `,"state":{"type":"completed"}`},
	))
	asking := linearAsking
	asking.ChangedSince = time.Date(2026, 1, 2, 2, 4, 5, 0, time.UTC)
	keptLinear(t, lin, asking)
	requests := api.Take()
	if len(requests) != 2 ||
		!strings.Contains(requests[0].String(), "2026-01-02T02:04:05Z") {
		t.Error("requests:", requests)
	}
	if open := openIssues(t, s); !slices.Equal(open, []string{"SPA-3"}) {
		t.Error("open:", open)
	}
	failed, err := askTracker(lin)(t.Context(), asking)
	if err != nil || failed == nil ||
		!strings.Contains(failed.Reason, "500") {
		t.Error(failed, err)
	}
	if open := openIssues(t, s); !slices.Equal(open, []string{"SPA-3"}) {
		t.Error("kept without an answer:", open)
	}
}

// keptLinear polls Linear through lin as asking says, which keeps what it
// brought.
func keptLinear(t *testing.T, lin tracker.PollCommand, asking schedule.Asking) {
	t.Helper()
	failed, err := askTracker(lin)(t.Context(), asking)
	if err != nil || failed != nil {
		t.Fatal(err, failed)
	}
}

// openIssues returns the identifier of each open issue of the followed
// projects that s keeps, as the Linear part's IssuesQuery reads them.
func openIssues(t *testing.T, s store.Store) []string {
	t.Helper()
	followed, err := defaultFollowed(t).Now(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	open, err := tracker.NewIssuesQuery(s).Open(t.Context(), followed.Projects())
	if err != nil {
		t.Fatal(err)
	}
	var identifiers []string
	for _, i := range open {
		identifiers = append(identifiers, i.Identifier)
	}
	slices.Sort(identifiers)
	return identifiers
}

// TestAskForgeForwardsPoll checks that askForge passes repositories, watched
// times, changed-since, and asked time unchanged to ForgePoller.
func TestAskForgeForwardsPoll(t *testing.T) {
	var got forge.Poll
	poller := fakeForgePoller{
		fn: func(_ context.Context, poll forge.Poll) (*forge.Failure, error) {
			got = poll
			return nil, nil
		},
	}
	followedAt := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	fromAt := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	since := time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC)
	asked := time.Date(2026, 12, 26, 11, 0, 0, 0, time.UTC)
	asking := schedule.Asking{
		Names:        []string{"o/r"},
		From:         map[string]time.Time{"o/r": fromAt},
		Followed:     map[string]time.Time{"o/r": followedAt},
		ChangedSince: since,
		Asked:        asked,
	}
	failed, err := askForge(poller)(t.Context(), asking)
	want := forge.Poll{
		Repositories: []string{"o/r"},
		Watched: map[string]forge.Watch{
			"o/r": {Followed: followedAt, From: fromAt},
		},
		ChangedSince: since,
		Asked:        asked,
	}
	if err != nil || failed != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got = %+v, failed = %+v, err = %v", got, failed, err)
	}
}

// TestAskForgeFailureAndError checks that askForge forwards a forge failure's
// four fields and passes through a database error without wrapping it as a
// service failure.
func TestAskForgeFailureAndError(t *testing.T) {
	until := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	wantFailure := &forge.Failure{
		Reason: "500", Until: until, BackOff: true, Redirected: false,
	}
	poller := fakeForgePoller{
		fn: func(context.Context, forge.Poll) (*forge.Failure, error) {
			return wantFailure, nil
		},
	}
	failed, err := askForge(poller)(t.Context(), gitHubAsking)
	if err != nil || failed == nil ||
		failed.Reason != "500" || !failed.Until.Equal(until) ||
		!failed.BackOff || failed.Redirected {
		t.Fatalf("failed = %+v, err = %v", failed, err)
	}

	boom := errors.New("db failed")
	errPoller := fakeForgePoller{
		fn: func(context.Context, forge.Poll) (*forge.Failure, error) {
			return nil, boom
		},
	}
	failed, err = askForge(errPoller)(t.Context(), gitHubAsking)
	if !errors.Is(err, boom) || failed != nil {
		t.Fatalf("err = %v, failed = %+v", err, failed)
	}
}

// TestAskDatabaseErrors checks deterministic database read error paths in
// askTracker and askForge.
func TestAskDatabaseErrors(t *testing.T) {
	home := t.TempDir()
	apply(t, home,
		`insert into issues values ('b', 'SPA-2', 'p', '', 'no JSON')`)
	api := testutil.NewFakeAPI(200, noIssues)
	s := opened(t, home)
	lin := servedLinear(t, s, api)
	if _, err := askTracker(lin)(t.Context(), linearAsking); err == nil {
		t.Error("expected askTracker database error on corrupt issue")
	}
	boom := errors.New("corrupt pull request")
	gh := fakeForgePoller{
		fn: func(context.Context, forge.Poll) (*forge.Failure, error) {
			return nil, boom
		},
	}
	if _, err := askForge(gh)(t.Context(), gitHubAsking); !errors.Is(
		err, boom,
	) {
		t.Error("expected askForge error on corrupt pull request")
	}
}

// TestAskKeepFails checks that a poll whose front door cannot keep what it
// brought is a failure of the database, not of the outside service.
func TestAskKeepFails(t *testing.T) {
	home := t.TempDir()
	refuse := func(table string) string {
		return `create trigger refuse_` + table + ` before insert on ` + table +
			` begin select raise(abort, 'no'); end`
	}
	apply(t, home, refuse("issues"))
	s := opened(t, home)
	lin := servedLinear(t, s,
		testutil.NewFakeAPI(200, issues([3]string{"a", "SPA-1"})))
	fromLinear, linearErr := askTracker(lin)(t.Context(), linearAsking)
	if linearErr == nil || fromLinear != nil {
		t.Error(fromLinear, linearErr)
	}
}

// TestBrokenStoredRows checks that a stored issue that cannot be read is a
// failure of the database.
func TestBrokenStoredRows(t *testing.T) {
	home := t.TempDir()
	apply(t, home,
		`insert into issues values ('a', 'SPA-1', 'p', 'finished', 'no JSON')`)
	linAPI := testutil.NewFakeAPI(200, titled)
	s := opened(t, home)
	lin := servedLinear(t, s, linAPI)
	if _, err := askTracker(lin)(t.Context(), linearAsking); err == nil {
		t.Error("read a broken issue")
	}
}

// titled is an answer with the stored issue a, renamed.
const titled = `{"data":{"list":{"pageInfo":{},"nodes":[{"id":"a",` +
	`"title":"new","project":{"id":"p","name":"one"}}]}}}`

// responded is when the records of the record tests last responded.
var responded = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// lastRecord is the statement that keeps, in row, the record of a poll that
// responded then, about what these tests follow, whose thing with key has
// been followed since then.
func lastRecord(t *testing.T, row, key string) string {
	t.Helper()
	last, err := json.Marshal(storage.Poll{
		Following: []storage.Followed{
			{Repository: "o/r", Project: "p", Name: "one"},
		},
		Responded: responded, FollowedSince: map[string]time.Time{key: responded},
	})
	if err != nil {
		t.Fatal(err)
	}
	return `insert into state values ('` + row + `', '` + string(last) + `')`
}

// refuseState is the statement that makes the database refuse every record.
const refuseState = `create trigger refuse_state before insert on state ` +
	`begin select raise(abort, 'no'); end`

// TestPollKeptBeforeRecord checks that the Linear part keeps what a poll
// brought before the poll itself is kept, and that a poll that cannot be kept
// loses nothing: the next poll asks again from the older time, and notes no
// change twice.
func TestPollKeptBeforeRecord(t *testing.T) {
	home := t.TempDir()
	apply(t, home,
		`insert into issues values ('a', 'SPA-1', 'p', '', `+
			`'{"id":"a","identifier":"SPA-1","project":{"id":"p"}}')`,
		lastRecord(t, storage.Tracker, "p"), refuseState)
	s := opened(t, home)
	api := testutil.NewFakeAPI(200, issues([3]string{
		"a", "SPA-1",
		`,"comments":{"nodes":[{"id":"c","createdAt":"2099-01-01T00:00:00Z"}]}`,
	}))
	lin := servedLinear(t, s, api)
	command := NewTracker(lin, defaultFollowed(t), s)
	ctx := t.Context()
	for i, refused := range []bool{true, false} {
		if !refused {
			apply(t, home, `drop trigger refuse_state`)
		}
		err := ranOnce(t, command, refused)
		requests := api.Take()
		kept, readErr := storage.Read(ctx, s)
		changes := column(t, home, `select kind from changes`)
		if (err != nil) != refused || readErr != nil ||
			kept.Tracker.Responded.Equal(responded) == !refused ||
			len(requests) == 0 ||
			!strings.Contains(requests[0].String(), "2026-01-02T02:04:05Z") ||
			!slices.Equal(changes, []string{"comment"}) {
			t.Error(i, err, readErr, kept.Tracker, changes, requests)
		}
	}
}

// TestForgePollKeptBeforeRecord checks that when saving the poll record fails,
// polling keeps the old Responded timestamp and retries on the next run.
func TestForgePollKeptBeforeRecord(t *testing.T) {
	home := t.TempDir()
	apply(t, home, lastRecord(t, storage.Forge, "o/r"), refuseState)
	s := opened(t, home)
	var polls []forge.Poll
	gh := fakeForgePoller{
		fn: func(_ context.Context, poll forge.Poll) (*forge.Failure, error) {
			polls = append(polls, poll)
			return nil, nil
		},
	}
	command := NewForge(gh, "GitHub", defaultFollowed(t), s)
	for i, refused := range []bool{true, false} {
		if !refused {
			apply(t, home, `drop trigger refuse_state`)
		}
		err := ranOnce(t, command, refused)
		kept, readErr := storage.Read(t.Context(), s)
		if (err != nil) != refused || readErr != nil ||
			kept.Forge.Responded.Equal(responded) == !refused ||
			len(polls) != i+1 ||
			!polls[i].ChangedSince.Equal(responded.Add(-time.Hour)) {
			t.Error(i, err, readErr, kept.Forge, polls)
		}
	}
}

// ranOnce runs command until its first poll is kept, or, when refused, until
// keeping it fails, and returns what Run returned.
func ranOnce(t *testing.T, command PollCommand, refused bool) error {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wake := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- command.Run(ctx, time.Now(), slog.New(slog.DiscardHandler), wake)
	}()
	if !refused {
		<-wake
		cancel()
	}
	return <-done
}

// TestAskFailure checks that each door's failure reaches the schedule whole,
// all four facts on both sides: why, when the service said to ask again,
// whether to back off, and a redirect.
func TestAskFailure(t *testing.T) {
	s := opened(t, t.TempDir())
	limited := testutil.NewFakeAPI(429, `{"message":"no"}`)
	limited.Header("Retry-After", "90")
	moved := testutil.NewFakeAPI(200, "{}")
	moved.Redirect(301, "https://example.com/graphql", "{}")
	until := time.Now().Add(90 * time.Second)
	for name, c := range map[string]struct {
		api        *testutil.FakeAPI
		failure    *forge.Failure
		reason     string
		redirected bool
	}{
		"limited": {
			limited,
			&forge.Failure{Reason: "429", Until: until, BackOff: true},
			"429", false,
		},
		"redirected": {
			moved,
			&forge.Failure{Reason: "redirect", Redirected: true},
			"redirect", true,
		},
	} {
		lin := servedLinear(t, s, c.api)
		gh := fakeForgePoller{
			fn: func(context.Context, forge.Poll) (*forge.Failure, error) {
				return c.failure, nil
			},
		}
		for side, ask := range map[string]schedule.Ask{
			"Linear": askTracker(lin), "GitHub": askForge(gh),
		} {
			asking := linearAsking
			if side == "GitHub" {
				asking = gitHubAsking
			}
			failed, err := ask(t.Context(), asking)
			if err != nil || failed == nil ||
				!strings.Contains(failed.Reason, c.reason) ||
				failed.BackOff == c.redirected ||
				failed.Until.IsZero() == !c.redirected ||
				failed.Redirected != c.redirected {
				t.Error(name, side, failed, err)
			}
		}
	}
}

// TestProgressQuery checks that zk dashboard reads whether the service that
// started last has polled what zk follows, failed or not, and each service
// whose last poll got no response, Linear first.
func TestProgressQuery(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	apply(t, home)
	s := opened(t, home)
	q := NewProgressQuery("GitHub", defaultFollowed(t), s)
	if got, err := q.Now(ctx); err != nil || got.Polled || got.Outages != nil {
		t.Error("before any service:", got, err)
	}
	started := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	followed := []storage.Followed{{Repository: "o/r", Project: "p", Name: "one"}}
	err := s.Started(ctx, store.Service{PID: 7, Started: started})
	if err == nil {
		err = storage.Keep(ctx, s, storage.Forge, storage.Poll{
			Service: started, Following: followed, Failure: "moved",
			Redirected: true,
		})
	}
	if err == nil {
		err = storage.Keep(ctx, s, storage.Tracker, storage.Poll{
			Service: started, Following: followed, Failure: "slow down",
			Responded: started,
		})
	}
	got, readErr := q.Now(ctx)
	want := Progress{Polled: true, Outages: []Outage{
		{Service: "Linear", Reason: "slow down", Responded: started},
		{Service: "GitHub", Forge: true, Reason: "moved", Redirected: true},
	}}
	if err != nil || readErr != nil || !reflect.DeepEqual(got, want) {
		t.Error(got, err, readErr)
	}
	apply(t, home, `drop table state`)
	if _, err := q.Now(ctx); err == nil {
		t.Error("read without a table state")
	}
	followErr := errors.New("followed read failed")
	bad := NewProgressQuery("GitHub", fakeFollowed{err: followErr}, s)
	if _, err := bad.Now(ctx); !errors.Is(err, followErr) {
		t.Error("read with failing followed:", err)
	}
}

// TestStandingsQuery checks that the review runner reads, for each service,
// whether what zk knows from it is current, why it gave no response and
// until when it said to wait.
func TestStandingsQuery(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	apply(t, home)
	s := opened(t, home)
	started := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	followed := []storage.Followed{{Repository: "o/r", Project: "p", Name: "one"}}
	until := started.Add(time.Hour)
	err := s.Started(ctx, store.Service{PID: 7, Started: started})
	if err == nil {
		err = storage.Keep(ctx, s, storage.Tracker, storage.Poll{
			Service: started, Following: followed, Responded: started,
		})
	}
	if err == nil {
		err = storage.Keep(ctx, s, storage.Forge, storage.Poll{
			Service: started, Following: followed, Responded: started,
			Failure: "slow down", Until: until,
		})
	}
	q := NewStandingsQuery("GitHub", defaultFollowed(t), s)
	got, readErr := q.Now(ctx)
	want := Standings{
		Tracker: Standing{Service: "Linear", Current: true},
		Forge: Standing{
			Service: "GitHub", Failure: "slow down", Until: until,
		},
	}
	if err != nil || readErr != nil || !reflect.DeepEqual(got, want) {
		t.Error(got, err, readErr)
	}
	apply(t, home, `drop table state`)
	if _, err := q.Now(ctx); err == nil {
		t.Error("read without a table state")
	}
}
