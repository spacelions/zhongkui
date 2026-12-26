package dashboard

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/keychain"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
)

// TestMain puts the fake security first on PATH before any test runs, so none
// can read the machine's own keys.
func TestMain(m *testing.M) {
	os.Exit(testutil.RunWithFakeSecurity(m))
}

// following is a stored row that follows project p.
const following = `insert into following values ('o/r', 'p', 'one')`

// broken is a stored issue of project whose text is not JSON.
func broken(project string) string {
	return `insert into issues values ('b', 'SPA-2', '` + project +
		`', '', 'not JSON')`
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

// run makes each statement on the database in home, past the store, which lets
// no flow do what these tests do to it.
func run(t *testing.T, home string, statements ...string) {
	t.Helper()
	opened(t, home) // makes the database and its tables
	db, err := sql.Open("sqlite", filepath.Join(home, "Library",
		"Application Support", "zk", "zk.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range statements {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

// flow returns a flow on home whose Linear does meanwhile and then answers
// each request with status and body.
func flow(
	t *testing.T, home string, status int, body string, meanwhile func(),
) Flow {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			meanwhile()
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		},
	))
	t.Cleanup(server.Close)
	// GitHub lists no open pull request. Its token is a fake one, so no
	// test runs the machine's gh.
	t.Setenv("GITHUB_TOKEN", "token-for-tests")
	hub := httptest.NewServer(testutil.NewFakeAPI(200, noPullRequests))
	t.Cleanup(hub.Close)
	return New(keychain.Keychain{}, linear.New(server.URL),
		github.New(hub.URL), "lin_api_fake_unit", home)
}

// noPullRequests is GitHub's answer for a repository without an open pull
// request.
const noPullRequests = `{"data":{"repository":{"pullRequests":` +
	`{"pageInfo":{},"nodes":[]}}}}`

// one is an answer with one issue, whose ID is id.
func one(id string) string {
	return `{"data":{"list":{"pageInfo":{},"nodes":[{"id":"` + id +
		`","identifier":"SPA-1","project":{"id":"p","name":"one"}}]}}}`
}

// TestEmptyID checks that an issue without an ID is an error, and that nothing
// of its answer is written.
func TestEmptyID(t *testing.T) {
	home := t.TempDir()
	run(t, home, following)
	_, err := flow(t, home, 200, one(""), func() {}).Look(t.Context())
	if err == nil || !strings.Contains(err.Error(), "zk.db") {
		t.Fatal(err)
	}
	view, err := store.ReadView[linear.Issue](t.Context(), opened(t, home))
	if err != nil || len(view.Issues) != 0 || !view.Linear.Answered.IsZero() {
		t.Error("something was written:", view, err)
	}
}

// TestCtrlC checks that canceling while zk waits for Linear is an error, not
// an answer that Linear did not give.
func TestCtrlC(t *testing.T) {
	home := t.TempDir()
	run(t, home, following)
	ctx, cancel := context.WithCancel(t.Context())
	_, err := flow(t, home, 200, one("a"), cancel).Look(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Look: %v", err)
	}
}

// newRepo makes a repository whose origin is o/r on GitHub, with the machine's
// git settings kept out.
func newRepo(t *testing.T) string {
	t.Helper()
	testutil.ClearRepoEnv(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"remote", "add", "origin", "git@github.com:o/r.git"},
	} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// TestStoreBrokenBefore checks that a stored issue that cannot be read stops
// the commands that read it.
func TestStoreBrokenBefore(t *testing.T) {
	repo := newRepo(t)
	// The issue of p is read with what is followed, and the one of q, which
	// is not, only once add takes q.
	for name, project := range map[string]string{
		"followed":     "p",
		"not followed": "q",
	} {
		home := t.TempDir()
		run(t, home, following, broken(project))
		f := flow(t, home, 200, `{"data":{"list":{"pageInfo":{},"nodes":[`+
			`{"id":"`+project+`","name":"one"}]}}}`, func() {})
		_, err := f.Add(t.Context(), repo, []string{"one"})
		if err == nil || !strings.Contains(err.Error(), "JSON") {
			t.Errorf("%s: Add: %v", name, err)
		}
		// The list shows the issues of what is followed only.
		_, err = f.Look(t.Context())
		if (err == nil) == (project == "p") {
			t.Errorf("%s: Look: %v", name, err)
		}
	}
	// A stored pull request is read once add takes its repository.
	home := t.TempDir()
	run(t, home, `insert into pull_requests values ('o/r', 1, '', 'not JSON')`)
	f := flow(t, home, 200, `{"data":{"list":{"pageInfo":{},"nodes":[`+
		`{"id":"p","name":"one"}]}}}`, func() {})
	_, err := f.Add(t.Context(), repo, []string{"one"})
	if err == nil || !strings.Contains(err.Error(), "JSON") {
		t.Errorf("a broken pull request: Add: %v", err)
	}
}

// TestStoreBrokenMeanwhile checks that a database that another program broke
// while zk waited for Linear is an error, whether zk then writes or reads.
func TestStoreBrokenMeanwhile(t *testing.T) {
	for name, c := range map[string]struct {
		status    int
		statement string
	}{
		"write": {200, `drop table if exists issues`},
		"read":  {500, `update issues set issue = 'not JSON'`},
		"read the pull requests": {
			200, `drop table if exists pull_requests`,
		},
	} {
		home := t.TempDir()
		run(t, home, following,
			`insert into issues values ('a', 'SPA-1', 'p', '', '{"id":"a"}')`)
		f := flow(t, home, c.status, one("a"), func() {
			run(t, home, c.statement)
		})
		if _, err := f.Look(t.Context()); err == nil ||
			!strings.Contains(err.Error(), "zk.db") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
