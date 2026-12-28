package poll

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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

const noIssues = `{"data":{"list":{"pageInfo":{},"nodes":[]}}}`

// followed is the poll that these tests make, the first one.
var followed = store.Poll{Following: []store.Followed{
	{Repository: "o/r", Project: "p", Name: "one"},
}}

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
	s, err := store.Open(t.Context(), home)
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

// keyed gives the fake keychain a Linear key, and the fake gh a login to every
// host for the service's GitHub client, which never reads GITHUB_TOKEN.
func keyed(t *testing.T) {
	t.Helper()
	work := t.TempDir()
	t.Setenv("WORK", work)
	t.Setenv("FAKE_GH_HOSTS", "*")
	t.Setenv("FAKE_GH_TOKEN", "token-for-tests")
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

// served returns a Linear client and the GitHub part's poll backed by these
// handlers.
func served(
	t *testing.T, onLinear, onGitHub http.Handler,
) (linear.Client, github.PollCommand) {
	t.Helper()
	keyed(t)
	lin := httptest.NewServer(onLinear)
	t.Cleanup(lin.Close)
	hub := httptest.NewServer(onGitHub)
	t.Cleanup(hub.Close)
	return linear.New(lin.URL), github.NewPollCommand(hub.URL)
}

// polledOnce polls GitHub through gh once, as the first poll, on a database
// of its own, and returns the marks of what it saw.
func polledOnce(t *testing.T, gh github.PollCommand) map[string]string {
	t.Helper()
	home := t.TempDir()
	apply(t, home)
	s := opened(t, home)
	answer, err := askGitHub(t.Context(), gh, s, followed, store.Poll{})
	if err == nil && answer.failure == nil {
		err = s.KeepPoll(t.Context(), store.GitHub, followed, answer.answers...)
	}
	if err != nil || answer.failure != nil {
		t.Fatal(err, answer.failure)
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

// TestAskLinear checks what a poll of Linear brings: changes since an hour
// before the last answer, and by ID the stored open issues that are no longer
// listed, one that Linear does not return counting as deleted.
func TestAskLinear(t *testing.T) {
	home := t.TempDir()
	apply(t, home,
		`insert into issues values ('a', 'SPA-1', 'p', '', '{"id":"a"}')`,
		`insert into issues values ('b', 'SPA-2', 'p', '', `+
			`'{"id":"b","identifier":"SPA-2","project":{"id":"p"}}')`,
		`insert into issues values ('c', 'SPA-3', 'p', '', '{"id":"c"}')`)
	api := testutil.NewFakeAPI(500, "{}")
	api.RespondOnce(200, issue("c"))
	api.RespondOnce(200, `{"data":{"list":{"pageInfo":{},"nodes":[{"id":"a",`+
		`"identifier":"SPA-1","project":{"id":"p"},`+
		`"state":{"type":"completed"}}]}}}`)
	lin, _ := served(t, api, api)
	s := opened(t, home)
	last := store.Poll{
		Answered: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	answer, err := askLinear(t.Context(), lin, s, followed, last)
	if err == nil && answer.failure == nil {
		err = s.KeepPoll(t.Context(), store.Linear, last, answer.answers...)
	}
	if err != nil || answer.failure != nil {
		t.Fatal(err, answer.failure)
	}
	requests := api.Take()
	if len(requests) != 2 ||
		!strings.Contains(requests[0].String(), "2026-01-02T02:04:05Z") {
		t.Error("requests:", requests)
	}
	// Followed or not, only the open ones are read.
	open, err := store.ReadOpenIssues[linear.Issue](
		t.Context(), s, []string{"p"},
	)
	if err != nil || len(open) != 1 || open[0].ID != "c" {
		t.Error(open, err)
	}
	gone := closedIssues(t, home)
	want := []string{"a finished", "b archived or deleted"}
	if !slices.Equal(gone, want) {
		t.Error(gone)
	}
}

// closedIssues returns the ID of each stored issue that is not open, with why.
func closedIssues(t *testing.T, home string) []string {
	t.Helper()
	return column(t, home, `select id || ' ' || closed from issues
		where closed <> '' order by id`)
}

// TestAskLinearFails checks that without a key, or an answer to either
// question, a poll has its reason and nothing to keep.
func TestAskLinearFails(t *testing.T) {
	home := t.TempDir()
	apply(t, home,
		`insert into issues values ('a', 'SPA-1', 'p', '', '{"id":"a"}')`)
	api := testutil.NewFakeAPI(500, "{}")
	lin, _ := served(t, api, api)
	s := opened(t, home)
	for _, first := range []string{"", noIssues} {
		if first != "" {
			api.RespondOnce(200, first)
		}
		answer, err := askLinear(t.Context(), lin, s, followed, store.Poll{})
		if err != nil || answer.failure == nil || answer.answers != nil ||
			!strings.Contains(answer.failure.Error(), "500") {
			t.Error(answer, err)
		}
	}
	// An answer that is not whole gives nothing to keep, not even its good
	// issue, and is no failure of the database.
	api.RespondOnce(200, `{"data":{"list":{"pageInfo":{},`+
		`"nodes":[{"id":"b"},null]}}}`)
	broken, err := askLinear(t.Context(), lin, s, followed, store.Poll{})
	if err != nil || broken.failure == nil || broken.answers != nil ||
		!strings.Contains(broken.failure.Error(), "without an ID") {
		t.Error(broken, err)
	}
	t.Setenv("WORK", t.TempDir())
	answer, err := askLinear(t.Context(), lin, s, followed, store.Poll{})
	if err != nil || answer.failure == nil ||
		!strings.HasPrefix(answer.failure.Error(), "no Linear key") {
		t.Error(answer, err)
	}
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

// TestAskGitHub checks that only the pull requests whose mark changed, and the
// stored open ones without a mark, are asked for in full, that one of the
// latter that GitHub does not return counts as gone, and that a changed one
// that it does not return is asked for again.
func TestAskGitHub(t *testing.T) {
	home := t.TempDir()
	api := &hub{
		marks:        []string{`{"id":"P1"}`, `{"id":"P2"}`, `{"id":"P3"}`},
		pullRequests: []string{pull("2", "OPEN"), pull("5", "MERGED")},
	}
	_, gh := served(t, api, api)
	// The same marks, kept by a poll that got every pull request in full.
	full := &hub{marks: api.marks, pullRequests: []string{
		pull("1", "OPEN"), pull("2", "OPEN"), pull("3", "OPEN"),
	}}
	_, ghFull := served(t, full, full)
	first := polledOnce(t, ghFull)
	stored := []string{
		seenRow(t, map[string]string{"P1": first["P1"], "P2": "old"}),
	}
	for _, number := range []string{"1", "5", "6"} {
		stored = append(stored, `insert into pull_requests values ('o/r', `+
			number+`, '', '`+pull(number, "OPEN")+`')`)
	}
	apply(t, home, stored...)
	s := opened(t, home)
	last := store.Poll{}
	// Its repository has been polled before, so what was seen counts.
	poll := followed
	poll.FollowedSince = map[string]time.Time{"o/r": {}}
	answer, err := askGitHub(t.Context(), gh, s, poll, last)
	if err == nil && answer.failure == nil {
		err = s.KeepPoll(t.Context(), store.GitHub, last, answer.answers...)
	}
	if err != nil || answer.failure != nil {
		t.Fatal(err, answer.failure)
	}
	want := [][]string{{"P2", "P3", "P5", "P6"}}
	if !slices.EqualFunc(api.asked, want, slices.Equal) {
		t.Error("asked in full for", api.asked)
	}
	if got := slices.Sorted(maps.Keys(keptSeen(t, home))); !slices.Equal(
		got, []string{"P1", "P2"},
	) {
		t.Error("seen:", got)
	}
	rows := column(t, home, `select number || ' ' || closed || ' ' ||
		json_extract(pull_request, '$.state') from pull_requests
		order by number`)
	wantRows := []string{
		"1  OPEN", "2  OPEN", "5 merged MERGED", "6 gone from GitHub GONE",
	}
	if !slices.Equal(rows, wantRows) {
		t.Errorf("%q", rows)
	}
}

// TestAskGitHubFails checks that without an answer to either question, a poll
// has its reason and nothing to keep.
func TestAskGitHubFails(t *testing.T) {
	home := t.TempDir()
	apply(t, home)
	api := testutil.NewFakeAPI(500, "{}")
	_, gh := served(t, api, api)
	s := opened(t, home)
	open := `{"data":{"repository":{"open":{"pageInfo":{},"nodes":[` +
		`{"id":"P1"}]},"recent":{"pageInfo":{},"nodes":[]}}}}`
	for _, first := range []string{"", open} {
		if first != "" {
			api.RespondOnce(200, first)
		}
		answer, err := askGitHub(t.Context(), gh, s, followed, store.Poll{})
		if err != nil || answer.failure == nil || answer.answers != nil ||
			!strings.Contains(answer.failure.Error(), "500") {
			t.Error(answer, err)
		}
	}
}

// TestRepositoriesAndProjects checks that each is asked about once.
func TestRepositoriesAndProjects(t *testing.T) {
	all := []store.Followed{
		{Repository: "o/r", Project: "q"},
		{Repository: "a/b", Project: "p"},
		{Repository: "O/R", Project: "p"},
	}
	got := repositories(all)
	if len(got) != 2 || got[0] != "a/b" || !strings.EqualFold(got[1], "o/r") ||
		!slices.Equal(projects(all), []string{"p", "q"}) {
		t.Error(got, projects(all))
	}
}

// TestAskDatabaseErrorsAndMain checks deterministic database read error paths
// in askLinear and askGitHub, and that askGitHub encodes repository main
// metadata when GitHub supplies it.
func TestAskDatabaseErrorsAndMain(t *testing.T) {
	home := t.TempDir()
	apply(t, home,
		`insert into issues values ('b', 'SPA-2', 'p', '', 'no JSON')`,
		`insert into pull_requests values ('o/r', 1, '', 'no JSON')`)
	api := testutil.NewFakeAPI(200, noIssues)
	lin, gh := served(t, api, api)
	s := opened(t, home)
	if _, err := askLinear(t.Context(), lin, s, followed, store.Poll{}); err ==
		nil {
		t.Error("expected askLinear database error on corrupt issue")
	}
	if _, err := askGitHub(t.Context(), gh, s, followed, store.Poll{}); err ==
		nil {
		t.Error("expected askGitHub database error on corrupt pull request")
	}

	home2 := t.TempDir()
	sha := strings.Repeat("a", 40)
	mainAPI := testutil.NewFakeAPI(200, `{"data":{"repository":{`+
		`"main":{"target":{"oid":"`+sha+`","settings":null},`+
		`"rules":{"totalCount":0,"pageInfo":{"hasNextPage":false},"nodes":[]}},`+
		`"open":{"pageInfo":{},"nodes":[]},`+
		`"recent":{"pageInfo":{},"nodes":[]}}}}`)
	_, gh2 := served(t, api, mainAPI)
	s2 := opened(t, home2)
	ans, err := askGitHub(t.Context(), gh2, s2, followed, store.Poll{})
	if err == nil && ans.failure == nil {
		err = s2.KeepPoll(t.Context(), store.GitHub, followed, ans.answers...)
	}
	branches := column(t, home2,
		`select value from github_polls where name = 'main_branches'`)
	if err != nil || ans.failure != nil || len(branches) != 1 ||
		!strings.Contains(branches[0], sha) {
		t.Fatalf("askGitHub main branches = %q, err = %v", branches, err)
	}
}
