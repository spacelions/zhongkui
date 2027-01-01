package github

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
)

func openForgeStore(t *testing.T, home string) store.Store {
	t.Helper()
	s := store.New(home)
	if err := s.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func forgeColumn(t *testing.T, home, query string) []string {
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

func keyedForge(t *testing.T) {
	t.Helper()
	t.Setenv("WORK", t.TempDir())
	t.Setenv("FAKE_GH_HOSTS", "*")
	t.Setenv("FAKE_GH_TOKEN", "token-for-tests")
	testutil.FakeProgram(t, "gh", testutil.FakeGh)
}

func servedForge(t *testing.T, s store.Store, api http.Handler) Poll {
	t.Helper()
	keyedForge(t)
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	return NewPoll(server.URL, s)
}

func polledForge(t *testing.T, gh Poll, p forge.Poll) {
	t.Helper()
	failed, err := gh.Run(t.Context(), p)
	if err != nil || failed != nil {
		t.Fatal(err, failed)
	}
}

func keptStates(
	t *testing.T, s store.Store, numbers ...int,
) []forge.PullRequestState {
	t.Helper()
	states := make([]forge.PullRequestState, 0, len(numbers))
	for _, n := range numbers {
		kept, _, err := NewPullRequests(s).One(t.Context(), "o/r", n)
		if err != nil {
			t.Fatal(err)
		}
		states = append(states, kept.State())
	}
	return states
}

func pullJSON(number, state string) string {
	return `{"id":"P` + number + `","number":` + number + `,"state":"` + state +
		`","repository":{"nameWithOwner":"o/r"}}`
}

type fakeHub struct {
	marks, pullRequests []string
	asked               [][]string
}

func (h *fakeHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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

type withholdingHub struct {
	*testutil.FakeGitHub
	withheld []string
	asked    [][]string
}

func (w *withholdingHub) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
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

// TestPollCommandIncrementalAndWithheld checks incremental fetching, missing
// pull requests marked gone, and re-fetching withheld pull requests.
func TestPollCommandIncrementalAndWithheld(t *testing.T) {
	home := t.TempDir()
	s := openForgeStore(t, home)
	api := &withholdingHub{FakeGitHub: testutil.NewFakeGitHub()}
	gh := servedForge(t, s, api)
	for _, n := range []int{1, 2, 5, 6} {
		api.Put("o/r", testutil.GitHubPullRequest{
			Number: n, Title: "feat[SPA-0]: one",
		})
	}
	polledForge(t, gh, forge.Poll{Repositories: []string{"o/r"}})
	api.asked = nil
	api.Put("o/r",
		testutil.GitHubPullRequest{Number: 2, Title: "feat[SPA-0]: two"},
		testutil.GitHubPullRequest{Number: 3, Title: "feat[SPA-0]: three"},
		testutil.GitHubPullRequest{
			Number: 5, Title: "feat[SPA-0]: one", State: "MERGED",
		})
	api.Remove("o/r", 6)
	api.withheld = []string{api.ID("o/r", 3)}
	p := forge.Poll{
		Repositories: []string{"o/r"},
		Watched:      map[string]forge.Watch{"o/r": {}},
	}
	polledForge(t, gh, p)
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
	var none forge.PullRequestState
	if got, wantStates := keptStates(t, s, 1, 2, 3, 5, 6),
		[]forge.PullRequestState{
			forge.PullRequestOpen, forge.PullRequestOpen, none,
			forge.PullRequestMerged, forge.PullRequestGone,
		}; !slices.Equal(got, wantStates) {
		t.Errorf("%q", got)
	}
	api.withheld, api.asked = nil, nil
	polledForge(t, gh, p)
	if !slices.EqualFunc(api.asked, [][]string{ids(3)}, slices.Equal) {
		t.Error("asked in full again for", api.asked)
	}
}

// TestPollCommandFailures checks that 500 errors on the first or second query
// return a Failure without writing github_polls.
func TestPollCommandFailures(t *testing.T) {
	home := t.TempDir()
	s := openForgeStore(t, home)
	api := testutil.NewFakeAPI(500, "{}")
	gh := servedForge(t, s, api)
	open := `{"data":{"repository":{"open":{"pageInfo":{},"nodes":[` +
		`{"id":"P1"}]},"recent":{"pageInfo":{},"nodes":[]}}}}`
	for _, first := range []string{"", open} {
		if first != "" {
			api.RespondOnce(200, first)
		}
		failed, err := gh.Run(t.Context(), forge.Poll{Repositories: []string{"o/r"}})
		if err != nil || failed == nil ||
			!strings.Contains(failed.Reason, "500") {
			t.Error(failed, err)
		}
	}
	if rows := forgeColumn(t, home,
		`select name from github_polls`); len(rows) != 0 {
		t.Error("kept without an answer:", rows)
	}
}

// TestPollCommandDatabaseErrorsAndMain checks corrupt open and merged rows,
// saving main-branch state, and refused github_polls writes.
func TestPollCommandDatabaseErrorsAndMain(t *testing.T) {
	home := t.TempDir()
	s := openForgeStore(t, home)
	run(t, home, `insert into pull_requests values ('o/r', 1, '', 'no JSON')`)
	gh := servedForge(t, s, testutil.NewFakeAPI(200, "{}"))
	if _, err := gh.Run(t.Context(), forge.Poll{Repositories: []string{"o/r"}}); err ==
		nil {
		t.Error("expected database error on corrupt open pull request")
	}

	homeClosed := t.TempDir()
	sClosed := openForgeStore(t, homeClosed)
	run(t, homeClosed,
		`insert into pull_requests values ('o/r', 1, 'merged', 'no JSON')`)
	closedHub := &fakeHub{
		marks:        []string{`{"id":"P1"}`},
		pullRequests: []string{pullJSON("1", "OPEN")},
	}
	ghClosed := servedForge(t, sClosed, closedHub)
	if _, err := ghClosed.Run(t.Context(),
		forge.Poll{Repositories: []string{"o/r"}}); err == nil {
		t.Error("expected database error on corrupt merged pull request")
	}

	homeMain := t.TempDir()
	sMain := openForgeStore(t, homeMain)
	sha := strings.Repeat("a", 40)
	mainAPI := testutil.NewFakeAPI(200, `{"data":{"repository":{`+
		`"main":{"target":{"oid":"`+sha+`","settings":null},`+
		`"rules":{"totalCount":0,"pageInfo":{"hasNextPage":false},"nodes":[]}},`+
		`"open":{"pageInfo":{},"nodes":[]},`+
		`"recent":{"pageInfo":{},"nodes":[]}}}}`)
	ghMain := servedForge(t, sMain, mainAPI)
	polledForge(t, ghMain, forge.Poll{Repositories: []string{"o/r"}})
	branches, err := NewPullRequests(sMain).MainBranches(t.Context())
	if err != nil || branches.Of("o/r").SHA() != sha {
		t.Fatalf("main branches = %+v, err = %v", branches, err)
	}

	homeRefuse := t.TempDir()
	sRefuse := openForgeStore(t, homeRefuse)
	run(t, homeRefuse,
		`create trigger refuse_github_polls before insert on github_polls `+
			`begin select raise(abort, 'no'); end`)
	ghRefuse := servedForge(t, sRefuse, testutil.NewFakeAPI(200,
		`{"data":{"repository":{"open":{"pageInfo":{},"nodes":[]},`+
			`"recent":{"pageInfo":{},"nodes":[]}}}}`))
	failed, err := ghRefuse.Run(t.Context(),
		forge.Poll{Repositories: []string{"o/r"}})
	if err == nil || failed != nil {
		t.Error(failed, err)
	}
}

// TestPollCommandFirstPollAfterUpdate checks that a legacy row without
// CreatedAt is re-fetched once in full without emitting spurious changes.
func TestPollCommandFirstPollAfterUpdate(t *testing.T) {
	home := t.TempDir()
	s := openForgeStore(t, home)
	run(t, home, `insert into pull_requests values ('o/r', 1, '', '`+
		pullJSON("1", "OPEN")+`')`)
	whole := strings.Replace(pullJSON("1", "OPEN"), `{`,
		`{"createdAt":"2099-01-01T00:00:00Z","comments":{"nodes":[`+
			`{"id":"c","createdAt":"2099-01-01T00:00:00Z"}]},`, 1)
	api := &fakeHub{
		marks:        []string{`{"id":"P1"}`},
		pullRequests: []string{whole},
	}
	gh := servedForge(t, s, api)
	homeSeed := t.TempDir()
	sSeed := openForgeStore(t, homeSeed)
	polledForge(t, servedForge(t, sSeed, api),
		forge.Poll{Repositories: []string{"o/r"}})
	var seen map[string]string
	for _, text := range forgeColumn(t, homeSeed,
		`select value from github_polls where name = 'seen'`) {
		if err := json.Unmarshal([]byte(text), &seen); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.Marshal(map[string]string{"P1": seen["P1"]})
	if err != nil {
		t.Fatal(err)
	}
	run(t, home, `insert into github_polls values ('seen', '`+string(raw)+`')`)
	api.asked = nil
	polledForge(t, gh, forge.Poll{
		Repositories: []string{"o/r"},
		ChangedSince: time.Now().Add(-time.Hour),
	})
	if !slices.EqualFunc(api.asked, [][]string{{"P1"}}, slices.Equal) {
		t.Error("asked in full for", api.asked)
	}
	ids := forgeColumn(t, home, `select json_extract(pull_request,
		'$.comments.nodes[0].id') from pull_requests`)
	changes := forgeColumn(t, home, `select kind from changes`)
	if !slices.Equal(ids, []string{"c"}) || len(changes) != 0 {
		t.Error(ids, changes)
	}
}

// TestPollCommandReplayDoesNotDuplicateChanges checks that replaying a poll
// from an older ChangedSince does not record the same check change twice.
func TestPollCommandReplayDoesNotDuplicateChanges(t *testing.T) {
	home := t.TempDir()
	s := openForgeStore(t, home)
	api := &withholdingHub{FakeGitHub: testutil.NewFakeGitHub()}
	gh := servedForge(t, s, api)
	responded := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	pr := testutil.GitHubPullRequest{
		Number: 1, Title: "feat[SPA-0]: one", Head: "h1", Created: responded,
	}
	api.Put("o/r", pr)
	polledForge(t, gh, forge.Poll{Repositories: []string{"o/r"}})
	pr.Checks = []testutil.GitHubCheck{{
		Name: "ci", Conclusion: "SUCCESS",
		CompletedAt: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC),
	}}
	api.Put("o/r", pr)
	api.asked = nil
	p := forge.Poll{
		Repositories: []string{"o/r"},
		Watched: map[string]forge.Watch{
			"o/r": {Followed: responded, From: responded.Add(-time.Hour)},
		},
		ChangedSince: responded.Add(-time.Hour),
	}
	for i, wantAsked := range []int{1, 0} {
		polledForge(t, gh, p)
		changes := forgeColumn(t, home, `select kind from changes`)
		asked := len(api.asked)
		api.asked = nil
		if asked != wantAsked || !slices.Equal(changes, []string{"check"}) {
			t.Error(i, changes, asked)
		}
	}
}

// TestPollCommandFollowedWindow checks that a check change counts from
// Followed while a new pull request outside From is skipped.
func TestPollCommandFollowedWindow(t *testing.T) {
	home := t.TempDir()
	s := openForgeStore(t, home)
	api := testutil.NewFakeGitHub()
	gh := servedForge(t, s, api)
	ran := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	created := ran.Add(-2 * time.Hour)
	api.Put("o/r", testutil.GitHubPullRequest{
		Number: 1, Title: "feat[SPA-0]: one", Head: "h1", Created: created,
	})
	polledForge(t, gh, forge.Poll{Repositories: []string{"o/r"}})
	api.Put("o/r", testutil.GitHubPullRequest{
		Number: 1, Title: "feat[SPA-0]: one", Head: "h1", Created: created,
		Checks: []testutil.GitHubCheck{
			{Name: "ci", Conclusion: "SUCCESS", CompletedAt: ran},
		},
	}, testutil.GitHubPullRequest{
		Number: 2, Title: "feat[SPA-0]: two", Head: "h2", Created: ran,
	})
	polledForge(t, gh, forge.Poll{
		Repositories: []string{"o/r"},
		Watched: map[string]forge.Watch{
			"o/r": {Followed: ran.Add(-time.Hour), From: ran.Add(time.Hour)},
		},
	})
	if changes := forgeColumn(t, home,
		`select kind from changes`); !slices.Equal(changes, []string{"check"}) {
		t.Error(changes)
	}
}
