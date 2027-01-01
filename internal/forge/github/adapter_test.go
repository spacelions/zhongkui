package github

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/testutil"
)

// TestPollFailure checks that a poll that got no response tells, in zk's
// words, when GitHub said to ask again, whether to back off, and a redirect,
// and that a refusal to read does neither.
func TestPollFailure(t *testing.T) {
	t.Setenv("WORK", t.TempDir())
	t.Setenv("FAKE_GH_TOKEN", "token-from-gh")
	t.Setenv("FAKE_GH_HOSTS", "127.0.0.1")
	testutil.FakeProgram(t, "gh", testutil.FakeGh)
	for name, c := range map[string]struct {
		status              int
		wait, reason        string
		backOff, redirected bool
	}{
		"limited":       {status: 429, reason: "429", backOff: true},
		"broken":        {status: 502, reason: "502", backOff: true},
		"forbidden":     {status: 403, reason: "403"},
		"asked to wait": {status: 429, wait: "90", reason: "429", backOff: true},
		"redirected":    {status: 301, reason: "redirect", redirected: true},
	} {
		t.Run(name, func(t *testing.T) {
			api := testutil.NewFakeAPI(c.status, `{"message":"no"}`)
			if c.redirected {
				api.Redirect(c.status, "https://example.com/graphql", `{}`)
			}
			api.Header("Retry-After", c.wait)
			server := httptest.NewServer(api)
			t.Cleanup(server.Close)
			before := time.Now()
			failure, err := NewPoll(server.URL, newMemStore()).Run(t.Context(),
				forge.Poll{Repositories: []string{"o/r"}, Asked: before})
			if err != nil || failure == nil ||
				!strings.Contains(failure.Reason, c.reason) ||
				failure.BackOff != c.backOff ||
				failure.Redirected != c.redirected ||
				failure.Until.IsZero() != (c.wait == "") {
				t.Fatal(failure, err)
			}
			if c.wait != "" && (failure.Until.Before(before.Add(90*time.Second)) ||
				failure.Until.After(time.Now().Add(90*time.Second))) {
				t.Error("asked to wait until", failure.Until)
			}
		})
	}
}

// TestPollZeroValueAndCheckResults checks fail-closed behavior of unconfigured
// Poll, CheckResults errors (matching forge.ErrRepository), and Remotes.
func TestPollZeroValueAndCheckResults(t *testing.T) {
	if failed, err := (Poll{}).Run(t.Context(), forge.Poll{}); err == nil ||
		failed != nil {
		t.Fatalf("zero Poll = (%v, %v)", failed, err)
	}
	res := forge.CheckResult{
		Name: "Protected files", HeadSHA: "sha", Passed: true,
		Title: "ok", Summary: "sum",
	}
	if err := (CheckResults{}).Write(t.Context(), "o/r", res); err == nil {
		t.Fatal("zero CheckResults succeeded")
	}
	t.Setenv("GITHUB_TOKEN", "ci-token")
	api := testutil.NewFakeAPI(http.StatusCreated, `{}`)
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	err := NewCheckResults(server.URL).Write(t.Context(), "bad", res)
	if !errors.Is(err, forge.ErrRepository) || err.Error() !=
		`creating the check run: "bad" is not a repository like owner/name` {
		t.Fatalf("bad repo err = %v", err)
	}
	if err := NewCheckResults(server.URL).Write(t.Context(), "o/r", res); err != nil {
		t.Fatalf("Write passed: %v", err)
	}
	failedRes := forge.CheckResult{
		Name: "Protected files", HeadSHA: "sha", Passed: false,
		Title: "no", Summary: "sum",
	}
	if err := NewCheckResults(server.URL).Write(t.Context(), "o/r", failedRes); err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	reqs := api.Take()
	if len(reqs) != 2 ||
		!strings.Contains(reqs[0].String(), `"conclusion": "success"`) ||
		!strings.Contains(reqs[1].String(), `"conclusion": "failure"`) {
		t.Fatalf("unexpected requests: %+v", reqs)
	}
	if got, err := (Remotes{}).RepositoryOf("git@github.com:o/r.git"); err != nil ||
		got != "o/r" {
		t.Fatalf("Remotes.RepositoryOf = (%q, %v)", got, err)
	}
	if _, err := (Remotes{}).RepositoryOf("https://user:secret@example.com/o/r"); err == nil ||
		strings.Contains(err.Error(), "secret") {
		t.Fatalf("Remotes leaked address: %v", err)
	}
}
