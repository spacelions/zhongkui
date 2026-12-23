package github

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// testToken is the token that these tests put in GITHUB_TOKEN.
const testToken = "token-for-tests"

// fakeGitHub starts a fake GitHub that answers with status and body, and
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
var failed = CheckRun{
	Name:       "Protected files",
	HeadSHA:    "0123456789abcdef0123456789abcdef01234567",
	Status:     "completed",
	Conclusion: "failure",
	Output: Output{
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
// whole answer, so the next call through the same client reuses the
// connection instead of opening another. Go's transport itself reads up to
// 256 KiB of an answer left unread, in the background, so this answer is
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

func TestCreateCheckRunWithoutToken(t *testing.T) {
	// A gh without a login, never the machine's own.
	fakeGh(t, "")
	api, client := fakeGitHub(t, http.StatusCreated, "{}")
	// Set but empty, then not set at all.
	t.Setenv("GITHUB_TOKEN", "")
	for _, unset := range []bool{false, true} {
		if unset {
			if err := os.Unsetenv("GITHUB_TOKEN"); err != nil {
				t.Fatal(err)
			}
		}
		err := client.CreateCheckRun(t.Context(), "owner/name", failed)
		want := "creating the check run: no GitHub token: " +
			"GITHUB_TOKEN is not set, and gh auth token failed: exit status 1"
		if err == nil || err.Error() != want {
			t.Errorf("CreateCheckRun without a token (unset %v): %v", unset, err)
		}
	}
	if requests := api.Take(); len(requests) != 0 {
		t.Errorf("GitHub got %d requests without a token, want none",
			len(requests))
	}
}

func TestCreateCheckRunRefused(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	tests := []struct {
		status int
		body   string
		want   string
	}{
		{
			http.StatusForbidden,
			`{"message": "Resource not accessible by integration",` +
				` "documentation_url": "https://docs.github.com/rest",` +
				` "status": "403"}`,
			"creating the check run: 403 Forbidden: " +
				"Resource not accessible by integration",
		},
		// Without a message, the status alone.
		{
			http.StatusUnprocessableEntity, `{"errors": []}`,
			"creating the check run: 422 Unprocessable Entity",
		},
		{
			http.StatusBadGateway, "<html>Bad gateway</html>",
			"creating the check run: 502 Bad Gateway",
		},
		// Another success is still not 201 Created.
		{http.StatusOK, "{}", "creating the check run: 200 OK"},
	}
	for _, tt := range tests {
		api, client := fakeGitHub(t, tt.status, tt.body)
		err := client.CreateCheckRun(t.Context(), "owner/name", failed)
		if err == nil || err.Error() != tt.want {
			t.Errorf("CreateCheckRun answered %d: %v; want %q",
				tt.status, err, tt.want)
		}
		if requests := api.Take(); len(requests) != 1 {
			t.Errorf("GitHub got %d requests, want 1", len(requests))
		}
	}
}

func TestCreateCheckRunUnreachable(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	err := New(server.URL).CreateCheckRun(t.Context(), "owner/name", failed)
	want := `creating the check run: Post "` + server.URL +
		`/repos/owner/name/check-runs": `
	if err == nil || !strings.HasPrefix(err.Error(), want) ||
		!errors.Is(err, syscall.ECONNREFUSED) {
		t.Errorf("CreateCheckRun with GitHub down: %v; want %q and the cause",
			err, want)
	}
}

func TestCreateCheckRunBadURL(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	err := New("http://a b").CreateCheckRun(t.Context(), "owner/name", failed)
	want := "creating the check run: " +
		"GITHUB_API_URL is not a web address like https://api.github.com"
	if err == nil || err.Error() != want {
		t.Errorf("CreateCheckRun at a bad URL: %v; want %q", err, want)
	}
}
