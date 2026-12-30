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

func setupFakeGh(t *testing.T) {
	t.Helper()
	t.Setenv("WORK", t.TempDir())
	t.Setenv("FAKE_GH_HOSTS", "*")
	t.Setenv("FAKE_GH_TOKEN", "token-for-tests")
	testutil.FakeProgram(t, "gh", testutil.FakeGh)
}

func openStore(t *testing.T, home string) store.Store {
	t.Helper()
	s := store.New(home)
	if err := s.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func column(t *testing.T, home, query string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(home, "Library",
		"Application Support", "zk", "zk.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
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

func pullJSON(number, state string) string {
	return `{"id":"P` + number + `","number":` + number + `,"state":"` + state +
		`","repository":{"nameWithOwner":"o/r"}}`
}

type markHub struct {
	marks, pullRequests []string
	asked               [][]string
}

func (h *markHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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

// TestPollIncrementalAndGone checks that once a repository has been polled,
// only changed pull requests and open ones without a mark are fetched in full,
// missing stored ones count as gone, and missing new ones are retried.
func TestPollIncrementalAndGone(t *testing.T) {
	home := t.TempDir()
	s := openStore(t, home)
	setupFakeGh(t)
	api := &withholdingHub{FakeGitHub: testutil.NewFakeGitHub()}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	poller := NewPoller(server.URL, s)
	for _, number := range []int{1, 2, 5, 6} {
		api.Put("o/r", testutil.GitHubPullRequest{
			Number: number, Title: "feat[SPA-0]: one",
		})
	}
	first := forge.Poll{Repositories: []string{"o/r"}}
	if failure, err := poller.Poll(t.Context(), first); err != nil ||
		failure != nil {
		t.Fatal(failure, err)
	}
	api.asked = nil
	api.Put("o/r",
		testutil.GitHubPullRequest{Number: 2, Title: "feat[SPA-0]: two"},
		testutil.GitHubPullRequest{Number: 3, Title: "feat[SPA-0]: three"},
		testutil.GitHubPullRequest{
			Number: 5, Title: "feat[SPA-0]: one", State: "MERGED",
		})
	api.Remove("o/r", 6)
	api.withheld = []string{api.ID("o/r", 3)}
	next := forge.Poll{
		Repositories: []string{"o/r"},
		Watched:      map[string]forge.Watch{"o/r": {}},
	}
	if failure, err := poller.Poll(t.Context(), next); err != nil ||
		failure != nil {
		t.Fatal(failure, err)
	}
	ids := func(numbers ...int) []string {
		all := make([]string, 0, len(numbers))
		for _, n := range numbers {
			all = append(all, api.ID("o/r", n))
		}
		return all
	}
	if !slices.EqualFunc(api.asked, [][]string{ids(2, 3, 5, 6)}, slices.Equal) {
		t.Error("asked in full for", api.asked)
	}
	reader := NewPullRequestReader(s)
	var states []forge.PullRequestState
	for _, number := range []int{1, 2, 3, 5, 6} {
		kept, _, err := reader.One(t.Context(), "o/r", number)
		if err != nil {
			t.Fatal(err)
		}
		states = append(states, kept.State)
	}
	var none forge.PullRequestState
	wantStates := []forge.PullRequestState{
		forge.PullRequestOpen, forge.PullRequestOpen, none,
		forge.PullRequestMerged, forge.PullRequestGone,
	}
	if !slices.Equal(states, wantStates) {
		t.Errorf("%q", states)
	}
	api.withheld, api.asked = nil, nil
	if failure, err := poller.Poll(t.Context(), next); err != nil ||
		failure != nil {
		t.Fatal(failure, err)
	}
	if !slices.EqualFunc(api.asked, [][]string{ids(3)}, slices.Equal) {
		t.Error("asked in full again for", api.asked)
	}
}

// TestPollFailsAndCorruptRows checks that HTTP failures leave github_polls
// empty and that corrupt rows or storage insert failures return errors.
func TestPollFailsAndCorruptRows(t *testing.T) {
	home := t.TempDir()
	s := openStore(t, home)
	setupFakeGh(t)
	api := testutil.NewFakeAPI(http.StatusInternalServerError, "{}")
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	poller := NewPoller(server.URL, s)
	open := `{"data":{"repository":{"open":{"pageInfo":{},"nodes":[` +
		`{"id":"P1"}]},"recent":{"pageInfo":{},"nodes":[]}}}}`
	for _, first := range []string{"", open} {
		if first != "" {
			api.RespondOnce(http.StatusOK, first)
		}
		failure, err := poller.Poll(t.Context(),
			forge.Poll{Repositories: []string{"o/r"}})
		if err != nil || failure == nil ||
			!strings.Contains(failure.Reason, "500") {
			t.Error(failure, err)
		}
	}
	if rows := column(t, home, `select name from github_polls`); len(rows) != 0 {
		t.Error("kept without an answer:", rows)
	}

	home2 := t.TempDir()
	s2 := openStore(t, home2)
	run(t, home2, `insert into pull_requests values ('o/r', 1, '', 'no JSON')`)
	okAPI := testutil.NewFakeAPI(http.StatusOK, open)
	okServer := httptest.NewServer(okAPI)
	t.Cleanup(okServer.Close)
	if _, err := NewPoller(okServer.URL, s2).Poll(t.Context(),
		forge.Poll{Repositories: []string{"o/r"}}); err == nil {
		t.Error("expected database error on corrupt pull request")
	}

	home3 := t.TempDir()
	s3 := openStore(t, home3)
	run(t, home3, `create trigger refuse_github_polls before insert on `+
		`github_polls begin select raise(abort, 'no'); end`)
	emptyAPI := testutil.NewFakeAPI(http.StatusOK,
		`{"data":{"repository":{"open":{"pageInfo":{},"nodes":[]},`+
			`"recent":{"pageInfo":{},"nodes":[]}}}}`)
	emptyServer := httptest.NewServer(emptyAPI)
	t.Cleanup(emptyServer.Close)
	if failure, err := NewPoller(emptyServer.URL, s3).Poll(t.Context(),
		forge.Poll{Repositories: []string{"o/r"}}); err == nil ||
		failure != nil {
		t.Error(failure, err)
	}
}

// TestPollMainAndLegacyRows checks encoding main metadata, re-fetching legacy
// rows without CreatedAt, and detecting errors on corrupt closed rows.
func TestPollMainAndLegacyRows(t *testing.T) {
	setupFakeGh(t)
	home := t.TempDir()
	s := openStore(t, home)
	sha := strings.Repeat("a", 40)
	mainAPI := testutil.NewFakeAPI(http.StatusOK, `{"data":{"repository":{`+
		`"main":{"target":{"oid":"`+sha+`","settings":null},`+
		`"rules":{"totalCount":0,"pageInfo":{"hasNextPage":false},"nodes":[]}},`+
		`"open":{"pageInfo":{},"nodes":[]},`+
		`"recent":{"pageInfo":{},"nodes":[]}}}}`)
	mainServer := httptest.NewServer(mainAPI)
	t.Cleanup(mainServer.Close)
	failure, err := NewPoller(mainServer.URL, s).Poll(t.Context(),
		forge.Poll{Repositories: []string{"o/r"}})
	branches, branchesErr := NewPullRequestReader(s).MainBranches(t.Context())
	if err != nil || failure != nil || branchesErr != nil ||
		branches.Of("o/r").SHA != sha {
		t.Fatalf("branches = %+v, failure = %+v, err = %v/%v",
			branches, failure, err, branchesErr)
	}

	home2 := t.TempDir()
	s2 := openStore(t, home2)
	run(t, home2, `insert into pull_requests values ('o/r', 1, '', '`+
		pullJSON("1", "OPEN")+`')`)
	whole := strings.Replace(pullJSON("1", "OPEN"), `{`,
		`{"createdAt":"2099-01-01T00:00:00Z","comments":{"nodes":[`+
			`{"id":"c","createdAt":"2099-01-01T00:00:00Z"}]},`, 1)
	api := &markHub{
		marks: []string{`{"id":"P1"}`}, pullRequests: []string{whole},
	}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	seedHome := t.TempDir()
	seedStore := openStore(t, seedHome)
	if f, e := NewPoller(server.URL, seedStore).Poll(t.Context(),
		forge.Poll{Repositories: []string{"o/r"}}); e != nil || f != nil {
		t.Fatal(f, e)
	}
	var seen map[string]string
	for _, text := range column(t, seedHome,
		`select value from github_polls where name = 'seen'`) {
		if err := json.Unmarshal([]byte(text), &seen); err != nil {
			t.Fatal(err)
		}
	}
	seenText, err := json.Marshal(map[string]string{"P1": seen["P1"]})
	if err != nil {
		t.Fatal(err)
	}
	run(t, home2,
		`insert into github_polls values ('seen', '`+string(seenText)+`')`)
	api.asked = nil
	if f, e := NewPoller(server.URL, s2).Poll(t.Context(), forge.Poll{
		Repositories: []string{"o/r"},
		ChangedSince: time.Now().Add(-time.Hour),
	}); e != nil || f != nil {
		t.Fatal(f, e)
	}
	if !slices.EqualFunc(api.asked, [][]string{{"P1"}}, slices.Equal) {
		t.Error("asked in full for", api.asked)
	}
	ids := column(t, home2, `select json_extract(pull_request,
		'$.comments.nodes[0].id') from pull_requests`)
	if !slices.Equal(ids, []string{"c"}) ||
		len(column(t, home2, `select kind from changes`)) != 0 {
		t.Error(ids)
	}

	home3 := t.TempDir()
	s3 := openStore(t, home3)
	run(t, home3,
		`insert into pull_requests values ('o/r', 1, 'merged', 'no JSON')`)
	if _, err := NewPoller(server.URL, s3).Poll(t.Context(),
		forge.Poll{Repositories: []string{"o/r"}}); err == nil {
		t.Error("read a broken closed pull request")
	}
}

// TestPollFollowedVsFrom checks that Watch.Followed and Watch.From stay
// distinct when recording changes on a kept pull request versus a new one.
func TestPollFollowedVsFrom(t *testing.T) {
	home := t.TempDir()
	s := openStore(t, home)
	setupFakeGh(t)
	api := testutil.NewFakeGitHub()
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	poller := NewPoller(server.URL, s)
	ran := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	created := ran.Add(-2 * time.Hour)
	api.Put("o/r", testutil.GitHubPullRequest{
		Number: 1, Title: "feat[SPA-0]: one", Head: "h1", Created: created,
	})
	if f, e := poller.Poll(t.Context(),
		forge.Poll{Repositories: []string{"o/r"}}); e != nil || f != nil {
		t.Fatal(f, e)
	}
	api.Put("o/r", testutil.GitHubPullRequest{
		Number: 1, Title: "feat[SPA-0]: one", Head: "h1", Created: created,
		Checks: []testutil.GitHubCheck{
			{Name: "ci", Conclusion: "SUCCESS", CompletedAt: ran},
		},
	}, testutil.GitHubPullRequest{
		Number: 2, Title: "feat[SPA-0]: two", Head: "h2", Created: ran,
	})
	if f, e := poller.Poll(t.Context(), forge.Poll{
		Repositories: []string{"o/r"},
		Watched: map[string]forge.Watch{
			"o/r": {Followed: ran.Add(-time.Hour), From: ran.Add(time.Hour)},
		},
	}); e != nil || f != nil {
		t.Fatal(f, e)
	}
	if got := column(t, home, `select kind from changes`); !slices.Equal(
		got, []string{"check"},
	) {
		t.Error(got)
	}
}
