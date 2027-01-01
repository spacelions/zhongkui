package client

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/testutil"
)

// testToken is the token that these tests put in GITHUB_TOKEN.
const testToken = "token-for-tests"

// fakeGitHub starts a fake GitHub that returns status and body, and
// returns it and a client for it.
func fakeGitHub(
	t *testing.T, status int, body string,
) (*testutil.FakeAPI, Client) {
	t.Helper()
	api := testutil.NewFakeAPI(status, body)
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	return api, New(server.URL)
}

// failed is the check run that these tests create.
var failed = GitHubCheckRun{
	Name:       "Protected files",
	HeadSHA:    "0123456789abcdef0123456789abcdef01234567",
	Status:     "completed",
	Conclusion: "failure",
	Output: GitHubOutput{
		Title:   "Protected files changed",
		Summary: "These files changed:\n\n```\nAGENTS.md\n```",
	},
}

func TestCreateCheckRun(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	api, client := fakeGitHub(t, http.StatusCreated, `{"id": 1}`)
	err := client.CreateCheckRun(t.Context(), "owner/name", failed)
	if err != nil {
		t.Fatalf("CreateCheckRun: %v", err)
	}
	requests := api.Take()
	if len(requests) != 1 {
		t.Fatalf("GitHub got %d requests, want 1", len(requests))
	}
	got := requests[0]
	// The summary, as JSON writes it.
	summary := `"These files changed:\n\n` + "```" + `\nAGENTS.md\n` + "```" + `"`
	want := `POST /repos/owner/name/check-runs
Authorization: Bearer token-for-tests
{
  "conclusion": "failure",
  "head_sha": "0123456789abcdef0123456789abcdef01234567",
  "name": "Protected files",
  "output": {
    "summary": ` + summary + `,
    "title": "Protected files changed"
  },
  "status": "completed"
}
`
	if got.String() != want {
		t.Errorf("GitHub got:\n%s\nwant:\n%s", got, want)
	}
	for name, value := range map[string]string{
		"Accept":               "application/vnd.github+json",
		"Content-Type":         "application/json",
		"X-GitHub-Api-Version": "2026-03-10",
	} {
		if got.Header.Get(name) != value {
			t.Errorf("header %s = %q, want %q", name, got.Header.Get(name), value)
		}
	}
}

// TestCreateCheckRunReusesConnection checks that a call reads GitHub's
// whole response, so the next call through the same client reuses the
// connection instead of opening another. Go's transport itself reads up to
// 256 KiB of a response left unread, in the background, so this response is
// longer: only the call's own reading lets the connection be reused.
func TestCreateCheckRunReusesConnection(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	long := `{"padding": "` + strings.Repeat("x", 512<<10) + `"}`
	server := httptest.NewUnstartedServer(
		testutil.NewFakeAPI(http.StatusCreated, long),
	)
	var conns atomic.Int32
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			conns.Add(1)
		}
	}
	server.Start()
	t.Cleanup(server.Close)
	client := New(server.URL)
	for range 2 {
		err := client.CreateCheckRun(t.Context(), "owner/name", failed)
		if err != nil {
			t.Fatalf("CreateCheckRun: %v", err)
		}
	}
	if n := conns.Load(); n != 1 {
		t.Errorf("two calls opened %d connections, want 1", n)
	}
}

func TestCreateCheckRunBadRepository(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	api, client := fakeGitHub(t, http.StatusCreated, "{}")
	err := client.CreateCheckRun(t.Context(), "not-a-repo", failed)
	if !errors.Is(err, forge.ErrRepository) {
		t.Errorf("got %v, want forge.ErrRepository", err)
	}
	if requests := api.Take(); len(requests) != 0 {
		t.Errorf("GitHub got %d requests, want 0", len(requests))
	}
}
