package testutil

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// FakeGitHub is an http.Handler that stands in for GitHub's GraphQL API as
// zk's poll asks it: for the marks of a repository's pull requests, with its
// main branch, and for pull requests by their IDs. A test describes each
// repository's main branch and pull requests in plain fields, and polls it
// through zk's own GitHub part, which keeps what it answered the way it
// always does. Each Put is a change on GitHub: it moves the pull requests'
// update time on, so that the next poll sees it; Remove deletes pull requests
// from GitHub. It is safe for concurrent use.
type FakeGitHub struct {
	mu sync.Mutex
	// repositories are by lower-case owner/name: GitHub does not tell
	// capitals apart in these names.
	repositories map[string]*fakeRepository
	// last is the latest update time given, so that each is later.
	last time.Time
}

// fakeRepository is one repository on FakeGitHub.
type fakeRepository struct {
	// name is owner/name, as it was first given.
	name         string
	main         GitHubMain
	pullRequests map[int]fakePullRequest
}

// fakePullRequest is a pull request on FakeGitHub, with when it last
// changed.
type fakePullRequest struct {
	GitHubPullRequest
	updated time.Time
}

// GitHubMain is a repository's main branch on FakeGitHub.
type GitHubMain struct {
	// SHA is main's latest commit, or "" for a main that GitHub gives no
	// commit for.
	SHA string
	// Settings is main's .zhongkui/config.toml, or "" when it has none.
	Settings string
	// Required are the checks that main's rules require.
	Required []GitHubRequiredCheck
}

// GitHubRequiredCheck is a check that main's rules require: its name, and
// the app that must report it, or 0 for any.
type GitHubRequiredCheck struct {
	Name  string
	AppID int64
}

// GitHubPullRequest is a pull request on FakeGitHub.
type GitHubPullRequest struct {
	Number int
	Title  string
	// Head is the latest commit's SHA, or "" for an answer without one.
	Head    string
	Created time.Time
	// Origin is "fork", "same", or "" for an answer that does not say
	// whether it comes from another repository.
	Origin string
	// State is OPEN when "", or MERGED or CLOSED.
	State string
	// Checks are the check runs on the latest commit.
	Checks []GitHubCheck
}

// GitHubCheck is a check run on a pull request's latest commit.
type GitHubCheck struct {
	Name  string
	AppID int64
	// Conclusion is how it ended, such as SUCCESS, or "" while it runs.
	Conclusion  string
	CompletedAt time.Time
}

// NewFakeGitHub returns a FakeGitHub with no repository.
func NewFakeGitHub() *FakeGitHub {
	return &FakeGitHub{repositories: map[string]*fakeRepository{}}
}

// ServeFakeGitHub starts a new FakeGitHub behind a local server for the rest
// of the test, and puts FakeGh first on PATH, logged in to the server's host
// with a token, since zk's poll takes the background service's token from
// gh. It returns the fake and the server's URL. It sets WORK, where FakeGh
// notes its calls, when the test has not.
func ServeFakeGitHub(t *testing.T) (*FakeGitHub, string) {
	t.Helper()
	if os.Getenv("WORK") == "" {
		t.Setenv("WORK", t.TempDir())
	}
	t.Setenv("FAKE_GH_HOSTS", "127.0.0.1")
	t.Setenv("FAKE_GH_TOKEN", "token-for-tests")
	FakeProgram(t, "gh", FakeGh)
	fake := NewFakeGitHub()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	return fake, server.URL
}

// Main makes main the main branch of repository, owner/name.
func (f *FakeGitHub) Main(repository string, main GitHubMain) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repository(repository).main = main
}

// Put adds these pull requests to repository, owner/name, or puts them in
// place of those with the same numbers, as changed now. It panics on an
// Origin other than "fork", "same" or "", so that a mistyped one fails the
// test instead of passing for a pull request from the same repository.
func (f *FakeGitHub) Put(
	repository string, pullRequests ...GitHubPullRequest,
) {
	for _, p := range pullRequests {
		switch p.Origin {
		case "", "same", "fork":
		default:
			panic(fmt.Sprintf("testutil: pull request %d has origin %q, "+
				`not "fork", "same" or ""`, p.Number, p.Origin))
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.repository(repository)
	for _, p := range pullRequests {
		updated := time.Now().UTC()
		if !updated.After(f.last) {
			updated = f.last.Add(time.Microsecond)
		}
		f.last = updated
		r.pullRequests[p.Number] = fakePullRequest{p, updated}
	}
}

// Remove deletes these pull requests from repository, owner/name: GitHub
// lists them no more, and gives null for their IDs. It adds no repository
// that was not put, so one that the login cannot read stays so.
func (f *FakeGitHub) Remove(repository string, numbers ...int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.repositories[strings.ToLower(repository)]
	if !ok {
		return
	}
	for _, n := range numbers {
		delete(r.pullRequests, n)
	}
}

// ID returns GitHub's ID of the pull request number of repository,
// owner/name, which must have been put.
func (f *FakeGitHub) ID(repository string, number int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.repositories[strings.ToLower(repository)]
	if !ok {
		panic("testutil: no repository " + repository + " was put")
	}
	return r.id(number)
}

// repository returns the repository named name, which it adds when f has
// none. The caller holds mu.
func (f *FakeGitHub) repository(name string) *fakeRepository {
	key := strings.ToLower(name)
	r, ok := f.repositories[key]
	if !ok {
		r = &fakeRepository{
			name: name, pullRequests: map[int]fakePullRequest{},
		}
		f.repositories[key] = r
	}
	return r
}

// ServeHTTP answers a question by IDs with those pull requests, and any
// other question with the marks of the repository that it names. A
// repository that f does not have is one that the login cannot read.
func (f *FakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var asked struct {
		Variables struct {
			Owner string   `json:"owner"`
			Name  string   `json:"name"`
			IDs   []string `json:"ids"`
		} `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&asked); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	var data any
	if ids := asked.Variables.IDs; ids != nil {
		data = map[string]any{nodesField: f.byID(ids)}
	} else {
		name := asked.Variables.Owner + "/" + asked.Variables.Name
		repository := f.repositories[strings.ToLower(name)]
		data = map[string]any{"repository": repository.marks()}
	}
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

// byID returns the pull requests with these IDs, in full, and null for each
// ID that f does not have. The caller holds mu.
func (f *FakeGitHub) byID(ids []string) []any {
	all := map[string]any{}
	for _, r := range f.repositories {
		for _, p := range r.pullRequests {
			all[r.id(p.Number)] = r.full(p)
		}
	}
	nodes := make([]any, 0, len(ids))
	for _, id := range ids {
		nodes = append(nodes, all[id])
	}
	return nodes
}
