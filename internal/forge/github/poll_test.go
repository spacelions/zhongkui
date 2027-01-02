package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/testutil"
)

type memStore struct {
	prs       map[string]forge.PullRequest
	seen      map[string]string
	main      map[string]forge.MainBranch
	changes   []forge.Change
	knownErr  error
	theseErr  error
	keepErr   error
	keepCalls int
}

func newMemStore() *memStore {
	return &memStore{
		prs:  map[string]forge.PullRequest{},
		main: map[string]forge.MainBranch{},
	}
}

func (m *memStore) Known(
	_ context.Context, repos []string,
) ([]forge.PullRequest, map[string]string, error) {
	if m.knownErr != nil {
		return nil, nil, m.knownErr
	}
	want := map[string]bool{}
	for _, r := range repos {
		want[strings.ToLower(r)] = true
	}
	var open []forge.PullRequest
	for _, p := range m.prs {
		if want[strings.ToLower(p.Repository)] &&
			p.ClosedReason() == "" {
			open = append(open, p)
		}
	}
	return open, maps.Clone(m.seen), nil
}

func (m *memStore) These(
	_ context.Context, pullRequests []forge.PullRequest,
) ([]forge.PullRequest, error) {
	if m.theseErr != nil {
		return nil, m.theseErr
	}
	var out []forge.PullRequest
	for _, p := range pullRequests {
		if kept, ok := m.prs[p.Key()]; ok {
			out = append(out, kept)
		}
	}
	return out, nil
}

func (m *memStore) KeepPoll(
	_ context.Context, snapshot forge.PollSnapshot,
	changed []forge.Change, _ time.Time,
) error {
	if m.keepErr != nil {
		return m.keepErr
	}
	m.keepCalls++
	for _, p := range snapshot.PullRequests {
		m.prs[p.Key()] = p
	}
	m.seen = maps.Clone(snapshot.Seen)
	for repo, b := range snapshot.Main {
		if b.SHA != "" {
			m.main[strings.ToLower(repo)] = b
		}
	}
	m.changes = append(m.changes, changed...)
	return nil
}

func (m *memStore) changeKinds() []string {
	out := make([]string, len(m.changes))
	for i, c := range m.changes {
		out[i] = c.Kind
	}
	return out
}

func keyedForge(t *testing.T) {
	t.Helper()
	t.Setenv("WORK", t.TempDir())
	t.Setenv("FAKE_GH_HOSTS", "*")
	t.Setenv("FAKE_GH_TOKEN", "token-for-tests")
	testutil.FakeProgram(t, "gh", testutil.FakeGh)
}

func servedForge(t *testing.T, s PullRequestStore, api http.Handler) Poll {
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

func keptStates(m *memStore, numbers ...int) []forge.PullRequestState {
	states := make([]forge.PullRequestState, 0, len(numbers))
	for _, n := range numbers {
		states = append(states, m.prs[forge.PullRequestKey("o/r", n)].State)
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
	s := newMemStore()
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
	if got, wantStates := keptStates(s, 1, 2, 3, 5, 6),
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

// TestPollCommandFailures checks that 500 errors return a Failure without
// saving poll metadata.
func TestPollCommandFailures(t *testing.T) {
	s := newMemStore()
	api := testutil.NewFakeAPI(500, "{}")
	gh := servedForge(t, s, api)
	open := `{"data":{"repository":{"open":{"pageInfo":{},"nodes":[` +
		`{"id":"P1"}]},"recent":{"pageInfo":{},"nodes":[]}}}}`
	for _, first := range []string{"", open} {
		if first != "" {
			api.RespondOnce(200, first)
		}
		failed, err := gh.Run(t.Context(), forge.Poll{Repositories: []string{"o/r"}})
		if err != nil || failed == nil || !strings.Contains(failed.Reason, "500") {
			t.Error(failed, err)
		}
	}
	if s.keepCalls != 0 {
		t.Error("kept without an answer:", s.keepCalls)
	}
}

// TestPollCommandStoreErrorsAndMain checks propagation of Known, These, and
// KeepPoll errors and saving main-branch state.
func TestPollCommandStoreErrorsAndMain(t *testing.T) {
	sKnown := newMemStore()
	sKnown.knownErr = errors.New("bad open row")
	gh := servedForge(t, sKnown, testutil.NewFakeAPI(200, "{}"))
	if _, err := gh.Run(t.Context(), forge.Poll{Repositories: []string{"o/r"}}); err == nil {
		t.Error("expected Known error")
	}

	sThese := newMemStore()
	sThese.theseErr = errors.New("bad merged row")
	closedHub := &fakeHub{
		marks:        []string{`{"id":"P1"}`},
		pullRequests: []string{pullJSON("1", "OPEN")},
	}
	if _, err := servedForge(t, sThese, closedHub).Run(
		t.Context(), forge.Poll{Repositories: []string{"o/r"}},
	); err == nil {
		t.Error("expected These error")
	}

	sMain := newMemStore()
	sha := strings.Repeat("a", 40)
	mainAPI := testutil.NewFakeAPI(200, `{"data":{"repository":{`+
		`"main":{"target":{"oid":"`+sha+`","settings":null},`+
		`"rules":{"totalCount":0,"pageInfo":{"hasNextPage":false},"nodes":[]}},`+
		`"open":{"pageInfo":{},"nodes":[]},`+
		`"recent":{"pageInfo":{},"nodes":[]}}}}`)
	polledForge(t, servedForge(t, sMain, mainAPI), forge.Poll{Repositories: []string{"o/r"}})
	if sMain.main["o/r"].SHA != sha {
		t.Fatalf("main branches = %+v", sMain.main)
	}

	sKeep := newMemStore()
	sKeep.keepErr = errors.New("refused")
	okAPI := testutil.NewFakeAPI(200,
		`{"data":{"repository":{"open":{"pageInfo":{},"nodes":[]},`+
			`"recent":{"pageInfo":{},"nodes":[]}}}}`)
	if failed, err := servedForge(t, sKeep, okAPI).Run(
		t.Context(), forge.Poll{Repositories: []string{"o/r"}},
	); err == nil || failed != nil {
		t.Error(failed, err)
	}
}

// TestPollCommandFirstPollAfterUpdate checks that a legacy row without
// CreatedAt is re-fetched once in full without emitting spurious changes.
func TestPollCommandFirstPollAfterUpdate(t *testing.T) {
	s := newMemStore()
	legacy := forge.PullRequest{
		RemoteID: "P1", Repository: "o/r", Number: 1, State: forge.PullRequestOpen,
	}
	s.prs[legacy.Key()] = legacy
	whole := strings.Replace(pullJSON("1", "OPEN"), `{`,
		`{"createdAt":"2099-01-01T00:00:00Z","comments":{"nodes":[`+
			`{"id":"c","createdAt":"2099-01-01T00:00:00Z"}]},`, 1)
	api := &fakeHub{
		marks:        []string{`{"id":"P1"}`},
		pullRequests: []string{whole},
	}
	sSeed := newMemStore()
	polledForge(t, servedForge(t, sSeed, api), forge.Poll{Repositories: []string{"o/r"}})
	s.seen = map[string]string{"P1": sSeed.seen["P1"]}
	api.asked = nil
	polledForge(t, servedForge(t, s, api), forge.Poll{
		Repositories: []string{"o/r"},
		ChangedSince: time.Now().Add(-time.Hour),
	})
	if !slices.EqualFunc(api.asked, [][]string{{"P1"}}, slices.Equal) {
		t.Error("asked in full for", api.asked)
	}
	kept := s.prs["o/r#1"]
	if len(kept.Comments) != 1 || kept.Comments[0].ID != "c" ||
		len(s.changes) != 0 {
		t.Error(kept.Comments, s.changes)
	}
}

// TestPollCommandReplayDoesNotDuplicateChanges checks that replaying a poll
// from an older ChangedSince does not record the same check change twice.
func TestPollCommandReplayDoesNotDuplicateChanges(t *testing.T) {
	s := newMemStore()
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
		asked := len(api.asked)
		api.asked = nil
		if asked != wantAsked || !slices.Equal(s.changeKinds(), []string{"check"}) {
			t.Error(i, s.changeKinds(), asked)
		}
	}
}

// TestPollCommandFollowedWindow checks that a check change counts from
// Followed while a new pull request outside From is skipped.
func TestPollCommandFollowedWindow(t *testing.T) {
	s := newMemStore()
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
	if !slices.Equal(s.changeKinds(), []string{"check"}) {
		t.Error(s.changeKinds())
	}
}

// TestPollFindsWatchedWhateverItsCase checks that a followed repository handed
// over in capitals, which GitHub spells in lower case, is not polled as new
// again and gets its changes recorded once.
func TestPollFindsWatchedWhateverItsCase(t *testing.T) {
	s := newMemStore()
	api := &withholdingHub{FakeGitHub: testutil.NewFakeGitHub()}
	gh := servedForge(t, s, api)
	followed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	pr := testutil.GitHubPullRequest{
		Number: 1, Title: "feat[SPA-0]: one", Head: "h1", Created: followed,
	}
	api.Put("spacelions/zhongkui", pr)
	const name = "SpaceLions/ZhongKui"
	polledForge(t, gh, forge.Poll{Repositories: []string{name}})
	pr.Checks = []testutil.GitHubCheck{{
		Name: "ci", Conclusion: "SUCCESS",
		CompletedAt: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC),
	}}
	api.Put("spacelions/zhongkui", pr)
	api.asked = nil
	p := forge.Poll{
		Repositories: []string{name},
		Watched:      forge.Watched{name: {Followed: followed, From: followed}},
		ChangedSince: followed,
	}
	for i, wantAsked := range []int{1, 0} {
		polledForge(t, gh, p)
		asked := len(api.asked)
		api.asked = nil
		if asked != wantAsked || !slices.Equal(s.changeKinds(), []string{"check"}) {
			t.Error(i, s.changeKinds(), asked)
		}
	}
}
