package polling

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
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

// keyed gives the fake gh a login to every host for the service's GitHub
// client, which never reads GITHUB_TOKEN.
func keyed(t *testing.T) {
	t.Helper()
	t.Setenv("WORK", t.TempDir())
	t.Setenv("FAKE_GH_HOSTS", "*")
	t.Setenv("FAKE_GH_TOKEN", "token-for-tests")
}

// fakeTracker implements Tracker without importing the concrete adapter.
type fakeTracker struct {
	run func(context.Context, tracker.Poll) (*tracker.Failure, error)
}

func (f fakeTracker) Run(
	ctx context.Context, poll tracker.Poll,
) (*tracker.Failure, error) {
	return f.run(ctx, poll)
}

// execSQL runs a SQL statement against home's zk.db.
func execSQL(
	ctx context.Context, home, query string, args ...any,
) error {
	db, err := sql.Open("sqlite", filepath.Join(home, "Library",
		"Application Support", "zk", "zk.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	_, err = db.ExecContext(ctx, query, args...)
	return err
}

// served returns a fake tracker poller and a real forge poller backed by
// onGitHub.
func served(
	t *testing.T, s store.Store,
	onTracker func(context.Context, tracker.Poll) (*tracker.Failure, error),
	onGitHub http.Handler,
) (Tracker, forge.PollCommand) {
	t.Helper()
	keyed(t)
	hub := httptest.NewServer(onGitHub)
	t.Cleanup(hub.Close)
	return fakeTracker{run: onTracker}, forge.NewPollCommand(hub.URL, s)
}

// polledOnce polls GitHub as api answers once, as the first poll, on a
// database of its own, and returns the marks of what it saw.
func polledOnce(t *testing.T, api http.Handler) map[string]string {
	t.Helper()
	home := t.TempDir()
	apply(t, home)
	s := opened(t, home)
	_, gh := served(t, s, nil, api)
	failed, err := askForge(gh)(t.Context(), gitHubAsking)
	if err != nil || failed != nil {
		t.Fatal(err, failed)
	}
	return keptSeen(t, home)
}

// keptSeen returns the marks of what was seen that the GitHub part keeps in
// home.
func keptSeen(t *testing.T, home string) map[string]string {
	t.Helper()
	var seen map[string]string
	for _, text := range column(t, home,
		`select value from github_polls where name = 'seen'`) {
		if err := json.Unmarshal([]byte(text), &seen); err != nil {
			t.Fatal(err)
		}
	}
	return seen
}

// seenRow is the statement that keeps these marks of what was seen, as the
// GitHub part does.
func seenRow(t *testing.T, seen map[string]string) string {
	t.Helper()
	text, err := json.Marshal(seen)
	if err != nil {
		t.Fatal(err)
	}
	return `insert into github_polls values ('seen', '` + string(text) + `')`
}

// TestAskLinear checks that askTracker passes the requested projects and
// ChangedSince to Tracker, keeps no changes on failure, and surfaces Failure.
func TestAskLinear(t *testing.T) {
	home := t.TempDir()
	apply(t, home)
	s := opened(t, home)
	var polls []tracker.Poll
	step := 0
	lin, _ := served(t, s,
		func(ctx context.Context, poll tracker.Poll) (*tracker.Failure, error) {
			polls = append(polls, poll)
			step++
			switch step {
			case 1:
				for _, pair := range [][2]string{
					{"a", "SPA-1"}, {"b", "SPA-2"}, {"c", "SPA-3"},
				} {
					if err := execSQL(ctx, home,
						`insert into issues values (?, ?, 'p', '', '{}')`,
						pair[0], pair[1]); err != nil {
						return nil, err
					}
				}
				return nil, nil
			case 2:
				if err := execSQL(ctx, home,
					`update issues set closed = 'finished' where id = 'a'`); err != nil {
					return nil, err
				}
				err := execSQL(ctx, home,
					`update issues set closed = 'archived or deleted' where id = 'b'`)
				return nil, err
			default:
				return &tracker.Failure{Reason: "500"}, nil
			}
		}, testutil.NewFakeAPI(500, "{}"))
	keptLinear(t, lin, linearAsking)
	if open := openIssues(t, home); !slices.Equal(
		open, []string{"SPA-1", "SPA-2", "SPA-3"},
	) {
		t.Fatal("kept by the first poll:", open)
	}
	asking := linearAsking
	asking.ChangedSince = time.Date(2026, 1, 2, 2, 4, 5, 0, time.UTC)
	keptLinear(t, lin, asking)
	if len(polls) != 2 || !slices.Equal(polls[1].Projects, []string{"p"}) ||
		!polls[1].ChangedSince.Equal(asking.ChangedSince) {
		t.Error("polls:", polls)
	}
	if open := openIssues(t, home); !slices.Equal(open, []string{"SPA-3"}) {
		t.Error("open:", open)
	}
	failed, err := askTracker(lin)(t.Context(), asking)
	if err != nil || failed == nil ||
		!strings.Contains(failed.Reason, "500") {
		t.Error(failed, err)
	}
	if open := openIssues(t, home); !slices.Equal(open, []string{"SPA-3"}) {
		t.Error("kept without an answer:", open)
	}
}

// keptLinear polls the tracker through lin as asking says.
func keptLinear(t *testing.T, lin Tracker, asking schedule.Asking) {
	t.Helper()
	failed, err := askTracker(lin)(t.Context(), asking)
	if err != nil || failed != nil {
		t.Fatal(err, failed)
	}
}

// openIssues returns sorted open identifiers of project p in home.
func openIssues(t *testing.T, home string) []string {
	t.Helper()
	identifiers := column(t, home,
		`select identifier from issues where closed = '' and project = 'p'`)
	slices.Sort(identifiers)
	return identifiers
}

// pull is a pull request of GitHub's in the state given, whose ID ends in its
// number.
func pull(number, state string) string {
	return `{"id":"P` + number + `","number":` + number + `,"state":"` + state +
		`","repository":{"nameWithOwner":"o/r"}}`
}

// hub is a GitHub with these open marks, which answers a question by ID with
// these pull requests, and notes the IDs that it was asked for.
type hub struct {
	marks, pullRequests []string
	asked               [][]string
}

func (h *hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var sent struct {
		Variables struct {
			IDs []string `json:"ids"`
		} `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	answer := `{"data":{"repository":{"open":{"pageInfo":{},"nodes":[` +
		strings.Join(h.marks, ",") +
		`]},"recent":{"pageInfo":{},"nodes":[]}}}}`
	if ids := sent.Variables.IDs; ids != nil {
		h.asked = append(h.asked, ids)
		answer = `{"data":{"nodes":[` + strings.Join(h.pullRequests, ",") + `]}}`
	}
	_, _ = io.WriteString(w, answer)
}

// withholding is a fake GitHub that notes the IDs that each question for
// pull requests in full asks for, and gives none of those in withheld, as
// GitHub does with one that it listed and then no longer has.
type withholding struct {
	*testutil.FakeGitHub
	withheld []string
	asked    [][]string
}

func (w *withholding) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	var sent struct {
		Query     string `json:"query"`
		Variables struct {
			IDs []string `json:"ids"`
		} `json:"variables"`
	}
	body, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(body, &sent)
	}
	if err != nil {
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	if ids := sent.Variables.IDs; ids != nil {
		w.asked = append(w.asked, ids)
		sent.Variables.IDs = slices.DeleteFunc(slices.Clone(ids),
			func(id string) bool { return slices.Contains(w.withheld, id) })
		body, _ = json.Marshal(sent)
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	w.FakeGitHub.ServeHTTP(rw, r)
}

// TestAskGitHub checks that once a repository has been polled, only the pull
// requests whose mark changed, and the stored open ones without a mark, are
// asked for in full, that one of the latter that GitHub does not return
// counts as gone, and that a changed one that it does not return is asked for
// again.
func TestAskGitHub(t *testing.T) {
	home := t.TempDir()
	apply(t, home)
	s := opened(t, home)
	keyed(t)
	api := &withholding{FakeGitHub: testutil.NewFakeGitHub()}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	gh := forge.NewPollCommand(server.URL, s)
	// A first poll keeps o/r's open #1, #2, #5 and #6.
	for _, number := range []int{1, 2, 5, 6} {
		api.Put("o/r", testutil.GitHubPullRequest{
			Number: number, Title: "feat[SPA-0]: one",
		})
	}
	keptGitHub(t, gh, gitHubAsking)
	api.asked = nil
	// Then #2 changed, #3 came, which GitHub lists and does not return, #5
	// was merged, and GitHub no longer has #6.
	api.Put("o/r",
		testutil.GitHubPullRequest{Number: 2, Title: "feat[SPA-0]: two"},
		testutil.GitHubPullRequest{Number: 3, Title: "feat[SPA-0]: three"},
		testutil.GitHubPullRequest{
			Number: 5, Title: "feat[SPA-0]: one", State: "MERGED",
		})
	api.Remove("o/r", 6)
	api.withheld = []string{api.ID("o/r", 3)}
	// Its repository has been polled before, so what was seen counts.
	asking := gitHubAsking
	asking.From = map[string]time.Time{"o/r": {}}
	asking.Followed = map[string]time.Time{"o/r": {}}
	keptGitHub(t, gh, asking)
	ids := func(numbers ...int) []string {
		all := make([]string, 0, len(numbers))
		for _, n := range numbers {
			all = append(all, api.ID("o/r", n))
		}
		return all
	}
	want := [][]string{ids(2, 3, 5, 6)}
	if !slices.EqualFunc(api.asked, want, slices.Equal) {
		t.Error("asked in full for", api.asked)
	}
	states := keptStates(t, s, 1, 2, 3, 5, 6)
	var none forge.PullRequestState
	if want := []forge.PullRequestState{
		forge.PullRequestOpen, forge.PullRequestOpen, none,
		forge.PullRequestMerged, forge.PullRequestGone,
	}; !slices.Equal(states, want) {
		t.Errorf("%q", states)
	}
	// GitHub now returns #3, which nothing changed since.
	api.withheld, api.asked = nil, nil
	keptGitHub(t, gh, asking)
	if want := [][]string{ids(3)}; !slices.EqualFunc(
		api.asked, want, slices.Equal,
	) {
		t.Error("asked in full again for", api.asked)
	}
}

// keptGitHub polls GitHub through gh as asking says, which keeps what it
// brought.
func keptGitHub(t *testing.T, gh forge.PollCommand, asking schedule.Asking) {
	t.Helper()
	failed, err := askForge(gh)(t.Context(), asking)
	if err != nil || failed != nil {
		t.Fatal(err, failed)
	}
}

// keptStates returns the state of each of these pull requests of o/r that s
// keeps, open or not, as the GitHub part's PullRequestsQuery reads them, or
// none for one that it does not keep.
func keptStates(
	t *testing.T, s store.Store, numbers ...int,
) []forge.PullRequestState {
	t.Helper()
	states := make([]forge.PullRequestState, 0, len(numbers))
	for _, number := range numbers {
		kept, _, err := forge.NewPullRequestsQuery(s).One(t.Context(), "o/r",
			number)
		if err != nil {
			t.Fatal(err)
		}
		states = append(states, kept.State)
	}
	return states
}

// TestAskGitHubFails checks that without an answer to either question, a poll
// has its reason and nothing to keep.
func TestAskGitHubFails(t *testing.T) {
	home := t.TempDir()
	apply(t, home)
	api := testutil.NewFakeAPI(500, "{}")
	s := opened(t, home)
	_, gh := served(t, s, nil, api)
	open := `{"data":{"repository":{"open":{"pageInfo":{},"nodes":[` +
		`{"id":"P1"}]},"recent":{"pageInfo":{},"nodes":[]}}}}`
	for _, first := range []string{"", open} {
		if first != "" {
			api.RespondOnce(200, first)
		}
		failed, err := askForge(gh)(t.Context(), gitHubAsking)
		if err != nil || failed == nil ||
			!strings.Contains(failed.Reason, "500") {
			t.Error(failed, err)
		}
	}
	if rows := column(t, home, `select name from github_polls`); len(rows) != 0 {
		t.Error("kept without an answer:", rows)
	}
}

// TestAskDatabaseErrorsAndMain checks deterministic database read error paths
// in askTracker and askForge, and that askForge encodes repository main
// metadata when GitHub supplies it.
func TestAskDatabaseErrorsAndMain(t *testing.T) {
	home := t.TempDir()
	apply(t, home,
		`insert into issues values ('b', 'SPA-2', 'p', '', 'no JSON')`,
		`insert into pull_requests values ('o/r', 1, '', 'no JSON')`)
	api := testutil.NewFakeAPI(200, "{}")
	s := opened(t, home)
	lin, gh := served(t, s,
		func(context.Context, tracker.Poll) (*tracker.Failure, error) {
			return nil, errors.New("a stored JSON text")
		}, api)
	if _, err := askTracker(lin)(t.Context(), linearAsking); err ==
		nil {
		t.Error("expected askTracker database error on corrupt issue")
	}
	if _, err := askForge(gh)(t.Context(), gitHubAsking); err ==
		nil {
		t.Error("expected askForge database error on corrupt pull request")
	}

	home2 := t.TempDir()
	apply(t, home2)
	sha := strings.Repeat("a", 40)
	mainAPI := testutil.NewFakeAPI(200, `{"data":{"repository":{`+
		`"main":{"target":{"oid":"`+sha+`","settings":null},`+
		`"rules":{"totalCount":0,"pageInfo":{"hasNextPage":false},"nodes":[]}},`+
		`"open":{"pageInfo":{},"nodes":[]},`+
		`"recent":{"pageInfo":{},"nodes":[]}}}}`)
	s2 := opened(t, home2)
	_, gh2 := served(t, s2, nil, mainAPI)
	ans, err := askForge(gh2)(t.Context(), gitHubAsking)
	var branches forge.MainBranches
	if err == nil && ans == nil {
		branches, err = forge.NewPullRequestsQuery(s2).MainBranches(t.Context())
	}
	if err != nil || ans != nil || branches.Of("o/r").SHA != sha {
		t.Fatalf("askForge main branches = %+v, err = %v", branches, err)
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
	apply(t, home, refuse("issues"), refuse("github_polls"))
	s := opened(t, home)
	lin, gh := served(t, s,
		func(ctx context.Context, _ tracker.Poll) (*tracker.Failure, error) {
			err := execSQL(ctx, home,
				`insert into issues values ('a', 'SPA-1', 'p', '', '{}')`)
			return nil, err
		},
		testutil.NewFakeAPI(200, `{"data":{"repository":{`+
			`"open":{"pageInfo":{},"nodes":[]},`+
			`"recent":{"pageInfo":{},"nodes":[]}}}}`))
	fromLinear, linearErr := askTracker(lin)(t.Context(), linearAsking)
	fromGitHub, gitHubErr := askForge(gh)(t.Context(), gitHubAsking)
	if linearErr == nil || fromLinear != nil || gitHubErr == nil ||
		fromGitHub != nil {
		t.Error(fromLinear, linearErr, fromGitHub, gitHubErr)
	}
}

// TestFirstPollAfterUpdate checks that the first poll of this zk, after one
// that kept marks and no times, asks for every pull request again, keeps their
// IDs, and notes no change.
func TestFirstPollAfterUpdate(t *testing.T) {
	home := t.TempDir()
	apply(t, home, `insert into pull_requests values ('o/r', 1, '', '`+
		pull("1", "OPEN")+`')`)
	whole := strings.Replace(pull("1", "OPEN"), `{`,
		`{"createdAt":"2099-01-01T00:00:00Z","comments":{"nodes":[`+
			`{"id":"c","createdAt":"2099-01-01T00:00:00Z"}]},`, 1)
	api := &hub{marks: []string{`{"id":"P1"}`}, pullRequests: []string{whole}}
	s := opened(t, home)
	_, gh := served(t, s, nil, api)
	marks := polledOnce(t, api)
	apply(t, home, seenRow(t, map[string]string{"P1": marks["P1"]}))
	api.asked = nil
	asking := gitHubAsking
	asking.ChangedSince = time.Now().Add(-time.Hour)
	failed, err := askForge(gh)(t.Context(), asking)
	if err != nil || failed != nil {
		t.Fatal(err, failed)
	}
	if !slices.EqualFunc(api.asked, [][]string{{"P1"}}, slices.Equal) {
		t.Error("asked in full for", api.asked)
	}
	ids := column(t, home, `select json_extract(pull_request,
		'$.comments.nodes[0].id') from pull_requests`)
	changes := column(t, home, `select kind from changes`)
	if !slices.Equal(ids, []string{"c"}) || len(changes) != 0 {
		t.Error(ids, changes)
	}
}

// TestBrokenStoredRows checks that a stored row that cannot be read, of an
// issue or a pull request that came, open or not, is a failure of the database.
func TestBrokenStoredRows(t *testing.T) {
	home := t.TempDir()
	apply(t, home,
		`insert into issues values ('a', 'SPA-1', 'p', 'finished', 'no JSON')`,
		`insert into pull_requests values ('o/r', 1, 'merged', 'no JSON')`)
	api := &hub{
		marks: []string{`{"id":"P1"}`}, pullRequests: []string{pull("1", "OPEN")},
	}
	s := opened(t, home)
	lin, gh := served(t, s,
		func(context.Context, tracker.Poll) (*tracker.Failure, error) {
			return nil, errors.New("a stored JSON text")
		}, api)
	if _, err := askTracker(lin)(t.Context(), linearAsking); err ==
		nil {
		t.Error("read a broken issue")
	}
	if _, err := askForge(gh)(t.Context(), gitHubAsking); err ==
		nil {
		t.Error("read a broken pull request")
	}
}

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
	var polls []tracker.Poll
	commented := false
	lin, _ := served(t, s,
		func(ctx context.Context, poll tracker.Poll) (*tracker.Failure, error) {
			polls = append(polls, poll)
			if !commented {
				commented = true
				err := execSQL(ctx, home,
					`insert into changes (service, item, kind, old_value,`+
						` new_value, who, through_program, happened,`+
						` noticed, link) values ('linear', 'a', 'comment',`+
						` '', '', '', 0, '', '', '')`)
				return nil, err
			}
			return nil, nil
		}, testutil.NewFakeAPI(200, "{}"))
	command := NewTracker(lin, "Linear", defaultFollowed(t), s)
	ctx := t.Context()
	for i, refused := range []bool{true, false} {
		if !refused {
			apply(t, home, `drop trigger refuse_state`)
		}
		err := ranOnce(t, command, refused)
		kept, readErr := storage.Read(ctx, s)
		changes := column(t, home, `select kind from changes`)
		wantSince := time.Date(2026, 1, 2, 2, 4, 5, 0, time.UTC)
		if (err != nil) != refused || readErr != nil ||
			kept.Tracker.Responded.Equal(responded) == !refused ||
			len(polls) == 0 || !polls[0].ChangedSince.Equal(wantSince) ||
			!slices.Equal(changes, []string{"comment"}) {
			t.Error(i, err, readErr, kept.Tracker, changes, polls)
		}
	}
}

// TestGitHubPollKeptBeforeRecord checks the same of the GitHub part: a poll
// whose record cannot be kept has kept the pull requests and the marks of
// what was seen, so the next poll asks for no pull request in full again,
// and notes no change twice.
func TestGitHubPollKeptBeforeRecord(t *testing.T) {
	home := t.TempDir()
	apply(t, home)
	s := opened(t, home)
	keyed(t)
	api := &withholding{FakeGitHub: testutil.NewFakeGitHub()}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	gh := forge.NewPollCommand(server.URL, s)
	pr := testutil.GitHubPullRequest{
		Number: 1, Title: "feat[SPA-0]: one", Head: "h1", Created: responded,
	}
	api.Put("o/r", pr)
	keptGitHub(t, gh, gitHubAsking)
	apply(t, home, lastRecord(t, storage.Forge, "o/r"), refuseState)
	pr.Checks = []testutil.GitHubCheck{{
		Name: "ci", Conclusion: "SUCCESS",
		CompletedAt: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC),
	}}
	api.Put("o/r", pr)
	api.asked = nil
	command := NewForge(gh, defaultFollowed(t), s)
	for i, refused := range []bool{true, false} {
		if !refused {
			apply(t, home, `drop trigger refuse_state`)
		}
		err := ranOnce(t, command, refused)
		kept, readErr := storage.Read(t.Context(), s)
		changes := column(t, home, `select kind from changes`)
		asked := len(api.asked)
		api.asked = nil
		if (err != nil) != refused || readErr != nil ||
			kept.Forge.Responded.Equal(responded) == !refused ||
			asked != map[bool]int{true: 1, false: 0}[refused] ||
			!slices.Equal(changes, []string{"check"}) {
			t.Error(i, err, readErr, kept.Forge, changes, asked)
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

// TestAskGitHubFollowed checks that GitHub is told since when zk has been
// writing down each repository's changes, apart from the time from which
// they count: a check run on a kept pull request counts from the former, and
// a pull request opened between the two does not count.
func TestAskGitHubFollowed(t *testing.T) {
	home := t.TempDir()
	apply(t, home)
	s := opened(t, home)
	keyed(t)
	api := testutil.NewFakeGitHub()
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	gh := forge.NewPollCommand(server.URL, s)
	ran := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	created := ran.Add(-2 * time.Hour)
	api.Put("o/r", testutil.GitHubPullRequest{
		Number: 1, Title: "feat[SPA-0]: one", Head: "h1", Created: created,
	})
	keptGitHub(t, gh, gitHubAsking)
	api.Put("o/r", testutil.GitHubPullRequest{
		Number: 1, Title: "feat[SPA-0]: one", Head: "h1", Created: created,
		Checks: []testutil.GitHubCheck{
			{Name: "ci", Conclusion: "SUCCESS", CompletedAt: ran},
		},
	}, testutil.GitHubPullRequest{
		Number: 2, Title: "feat[SPA-0]: two", Head: "h2", Created: ran,
	})
	asking := gitHubAsking
	asking.From = map[string]time.Time{"o/r": ran.Add(time.Hour)}
	asking.Followed = map[string]time.Time{"o/r": ran.Add(-time.Hour)}
	keptGitHub(t, gh, asking)
	if changes := column(t, home, `select kind from changes`); !slices.Equal(
		changes, []string{"check"},
	) {
		t.Error(changes)
	}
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
		failure    *tracker.Failure
		reason     string
		redirected bool
	}{
		"limited": {
			api: limited,
			failure: &tracker.Failure{
				Reason: "429", Until: until, BackOff: true,
			},
			reason: "429",
		},
		"redirected": {
			api: moved,
			failure: &tracker.Failure{
				Reason: "redirect", Redirected: true,
			},
			reason: "redirect", redirected: true,
		},
	} {
		lin, gh := served(t, s,
			func(context.Context, tracker.Poll) (*tracker.Failure, error) {
				return c.failure, nil
			}, c.api)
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
	q := NewProgressQuery("Linear", defaultFollowed(t), s)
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
	bad := NewProgressQuery("Linear", fakeFollowed{err: followErr}, s)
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
	q := NewStandingsQuery("Linear", defaultFollowed(t), s)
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
