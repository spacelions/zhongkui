package client

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/httpapi"
	"github.com/spacelions/zhongkui/internal/testutil"
)

const sampleCommit = "0123456789abcdef0123456789abcdef01234567"

func TestCreateReview(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	reply := `{"id": 80, ` +
		`"html_url": "https://github.com/owner/name/pull/42#pullrequestreview-80"}`
	api, client := fakeGitHub(t, http.StatusOK, reply)
	body := "**Round 1 review (Gemini)**\n\n<!-- zk:run:abc -->"
	got, err := client.CreateReview(
		t.Context(), "owner/name", 42, sampleCommit, body,
	)
	if err != nil {
		t.Fatalf("CreateReview: %v", err)
	}
	wantReview := GitHubCreatedReview{
		ID:  80,
		URL: "https://github.com/owner/name/pull/42#pullrequestreview-80",
	}
	if got != wantReview {
		t.Errorf("got %+v, want %+v", got, wantReview)
	}
	requests := api.Take()
	if len(requests) != 1 {
		t.Fatalf("GitHub got %d requests, want 1", len(requests))
	}
	req := requests[0]
	wantReq := `POST /repos/owner/name/pulls/42/reviews
Authorization: Bearer token-for-tests
{
  "body": "**Round 1 review (Gemini)**\n\n<!-- zk:run:abc -->",
  "commit_id": "0123456789abcdef0123456789abcdef01234567",
  "event": "COMMENT"
}
`
	if req.String() != wantReq {
		t.Errorf("GitHub got:\n%s\nwant:\n%s", req, wantReq)
	}
	for name, value := range map[string]string{
		"Accept":               "application/vnd.github+json",
		"Content-Type":         "application/json",
		"X-GitHub-Api-Version": "2026-03-10",
	} {
		if req.Header.Get(name) != value {
			t.Errorf("header %s = %q, want %q", name, req.Header.Get(name), value)
		}
	}

	// SHA-256 commit ID (64 lowercase hex chars) is also accepted.
	sha256 := strings.Repeat("a", 64)
	if _, err := client.CreateReview(
		t.Context(), "owner/name", 42, sha256, "ok",
	); err != nil {
		t.Errorf("CreateReview with SHA-256: %v", err)
	}
}

// TestCreateReviewValidationBeforeToken checks that invalid inputs and client
// settings fail before fetching a token or sending any request.
func TestCreateReviewValidationBeforeToken(t *testing.T) {
	log := fakeGh(t, "token-from-gh")
	api, client := fakeGitHub(t, http.StatusOK, `{"id":1,"html_url":"u"}`)

	bad := map[string]struct {
		client Client
		repo   string
		number int
		sha    string
		body   string
		target error
	}{
		"bad repo": {
			client, "not-a-repo", 1, sampleCommit, "hi", forge.ErrRepository,
		},
		"zero number": {
			client, "owner/name", 0, sampleCommit, "hi", nil,
		},
		"negative number": {
			client, "owner/name", -3, sampleCommit, "hi", nil,
		},
		"short sha": {
			client, "owner/name", 1, "abcdef", "hi", nil,
		},
		"uppercase sha": {
			client, "owner/name", 1, strings.ToUpper(sampleCommit), "hi", nil,
		},
		"empty body": {
			client, "owner/name", 1, sampleCommit, " \n\t ", nil,
		},
		"bad address": {
			New("ftp://invalid"), "owner/name", 1, sampleCommit, "hi", nil,
		},
		"zero client": {
			Client{}, "owner/name", 1, sampleCommit, "hi", nil,
		},
	}
	for name, tc := range bad {
		_, err := tc.client.CreateReview(
			t.Context(), tc.repo, tc.number, tc.sha, tc.body,
		)
		if err == nil {
			t.Errorf("%s: expected error", name)
		}
		if tc.target != nil && !errors.Is(err, tc.target) {
			t.Errorf("%s: got %v, want %v", name, err, tc.target)
		}
	}
	if requests := api.Take(); len(requests) != 0 {
		t.Errorf("GitHub got %d requests, want 0", len(requests))
	}
	if _, err := os.Stat(log); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("gh ran on invalid input: stat %v", err)
	}
}

// TestCreateReviewErrorsAndRetry checks HTTP 200 requirement, Retry-After
// propagation, redirect refusal, token masking, 401 token renewal, and
// response validation.
func TestCreateReviewErrorsAndRetry(t *testing.T) {
	// 201 Created is rejected because review creation expects 200 OK.
	t.Setenv("GITHUB_TOKEN", testToken)
	api, client := fakeGitHub(t, http.StatusCreated, `{"id":1,"html_url":"u"}`)
	if _, err := client.CreateReview(
		t.Context(), "owner/name", 1, sampleCommit, "text",
	); err == nil {
		t.Fatal("CreateReview accepted 201 Created")
	}

	// Rate limit with Retry-After exposes StatusError.RetryAt() and masks token.
	api.Header("Retry-After", "900")
	api.Respond(http.StatusTooManyRequests,
		`{"message":"slow down `+testToken+`"}`)
	before := time.Now()
	_, err := client.CreateReview(
		t.Context(), "owner/name", 1, sampleCommit, "text",
	)
	statusErr, ok := errors.AsType[*httpapi.StatusError](err)
	if !ok || statusErr.StatusCode() != http.StatusTooManyRequests {
		t.Fatalf("got %v, want 429 StatusError", err)
	}
	if strings.Contains(err.Error(), testToken) ||
		!strings.Contains(err.Error(), "***") {
		t.Errorf("token not masked in error: %v", err)
	}
	retryAt := statusErr.RetryAt()
	if retryAt.Before(before.Add(890*time.Second)) ||
		retryAt.After(time.Now().Add(910*time.Second)) {
		t.Errorf("unexpected RetryAt: %v", retryAt)
	}
	api.Header("Retry-After", "")

	// Redirect is refused and wraps httpapi.ErrRedirect.
	api.Redirect(http.StatusMovedPermanently, "https://example.invalid/new", "")
	_, err = client.CreateReview(
		t.Context(), "owner/name", 1, sampleCommit, "text",
	)
	if !errors.Is(err, httpapi.ErrRedirect) {
		t.Errorf("redirect error = %v, want httpapi.ErrRedirect", err)
	}

	// Malformed JSON and missing ID/URL fail cleanly, each with its message.
	const doing = "creating the pull request review: "
	const notJSON = doing + "the response is not GitHub's JSON"
	const noID = doing + "the response has no review ID or URL"
	for name, c := range map[string]struct{ body, want string }{
		"not json": {"not json", notJSON},
		"missing id": {
			`{"id": 0, "html_url": "https://github.com/o/r/pull/1"}`, noID,
		},
		"missing url": {`{"id": 9, "html_url": "   "}`, noID},
	} {
		api.Respond(http.StatusOK, c.body)
		_, err := client.CreateReview(
			t.Context(), "owner/name", 1, sampleCommit, "text",
		)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: %v; want %q", name, err, c.want)
		}
	}

	// 401 refreshes token once through gh and succeeds.
	log := fakeGh(t, "old-token new-token")
	api, client = fakeGitHub(t, http.StatusOK,
		`{"id": 7, "html_url": "https://github.com/o/r/pull/1#r7"}`)
	api.RespondOnce(http.StatusUnauthorized, refusedBody)
	got, err := client.CreateReview(
		t.Context(), "owner/name", 1, sampleCommit, "text",
	)
	if err != nil || got.ID != 7 {
		t.Fatalf("401 renewal: got=%+v err=%v", got, err)
	}
	checkSent(t, api, "old-token", "new-token")
	checkLog(t, log, ghLog+ghLog)
}

// TestServiceReviewChecksFirstAndUsesGhToken checks that NewForService refuses
// invalid repositories before fetching a token and uses gh's token instead of
// GITHUB_TOKEN.
func TestServiceReviewChecksFirstAndUsesGhToken(t *testing.T) {
	posted, err := NewForService("http://127.0.0.1:9").CreateReview(
		t.Context(), "not a repository", 1, "abc", "body",
	)
	if !errors.Is(err, forge.ErrRepository) || posted != (GitHubCreatedReview{}) {
		t.Error(posted, err)
	}
	t.Setenv("GITHUB_TOKEN", "token-from-env")
	log := fakeGh(t, "token-from-gh")
	api := testutil.NewFakeAPI(http.StatusOK,
		`{"id": 80, "html_url": "https://github.com/o/r/pull/7#r80"}`)
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	svc := NewForService(server.URL)
	posted, err = svc.CreateReview(
		t.Context(), "o/r", 7, sampleCommit, "the review",
	)
	if err != nil || posted != (GitHubCreatedReview{
		ID: 80, URL: "https://github.com/o/r/pull/7#r80",
	}) {
		t.Fatal(posted, err)
	}
	reqs := api.Take()
	if len(reqs) != 1 || !strings.Contains(reqs[0].String(), "Bearer token-from-gh") {
		t.Fatalf("unexpected requests: %+v", reqs)
	}
	checkLog(t, log, ghLog)
}
