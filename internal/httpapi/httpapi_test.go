package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// token is the token that these tests hide.
const token = "token-for-tests"

// call returns a call to address that expects 200, whose message is the
// whole answer.
func call(address string) Call {
	return Call{
		Address: address,
		Path:    "/things",
		Header:  http.Header{"Authorization": {"Bearer " + token}},
		Body:    map[string]int{"n": 1},
		Token:   token,
		Status:  http.StatusOK,
		Message: func(answer []byte) string { return string(answer) },
	}
}

// fake starts a fake API that answers with status and body.
func fake(t *testing.T, status int, body string) (*testutil.FakeAPI, string) {
	t.Helper()
	api := testutil.NewFakeAPI(status, body)
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	return api, server.URL
}

// transport is an http.RoundTripper made of a function.
type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestPost(t *testing.T) {
	api, address := fake(t, http.StatusOK, `{"ok": true}`)
	answer, err := Post(t.Context(), &http.Client{}, call(address))
	if err != nil || string(answer) != `{"ok": true}` {
		t.Fatalf("Post = %q, %v", answer, err)
	}
	requests := api.Take()
	if len(requests) != 1 {
		t.Fatalf("got %d requests, want 1", len(requests))
	}
	want := "POST /things\nAuthorization: Bearer " + token +
		"\n{\n  \"n\": 1\n}\n"
	if got := requests[0].String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if got := requests[0].Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
}

// TestAnswerWithoutToken checks that a good answer that repeats the token is
// returned without it.
func TestAnswerWithoutToken(t *testing.T) {
	_, address := fake(t, http.StatusOK, `{"name": "`+token+`"}`)
	answer, err := Post(t.Context(), &http.Client{}, call(address))
	if err != nil || string(answer) != `{"name": "***"}` {
		t.Errorf("Post = %q, %v", answer, err)
	}
}

// TestRefused checks that a refusal that repeats the token hides it and
// still gives its status.
func TestRefused(t *testing.T) {
	_, address := fake(t, http.StatusUnauthorized, "bad "+token)
	_, err := Post(t.Context(), &http.Client{}, call(address))
	status, ok := errors.AsType[*StatusError](err)
	if !ok || status.Code != http.StatusUnauthorized ||
		errors.Is(err, ErrRedirect) {
		t.Fatalf("Post: %v; want a StatusError with 401, not a redirect", err)
	}
	if want := "401 Unauthorized: bad ***"; err.Error() != want {
		t.Errorf("Post: %q; want %q", err, want)
	}
}

// TestRedirect checks that no redirect is followed, even through a client
// that would follow it, and that the error gives its status without the
// token.
func TestRedirect(t *testing.T) {
	target, elsewhere := fake(t, http.StatusOK, "{}")
	api, address := fake(t, http.StatusOK, "{}")
	follow := func(*http.Request, []*http.Request) error { return nil }
	client := &http.Client{CheckRedirect: follow}
	for _, code := range []int{301, 302, 303, 307, 308} {
		api.Redirect(code, elsewhere, "moved "+token)
		_, err := Post(t.Context(), client, call(address))
		status, ok := errors.AsType[*StatusError](err)
		if !ok || status.Code != code || !errors.Is(err, ErrRedirect) {
			t.Fatalf("Post: %v; want a redirect with %d", err, code)
		}
		want := fmt.Sprintf("HTTP redirect not followed: %d %s: moved ***",
			code, http.StatusText(code))
		if err.Error() != want {
			t.Errorf("Post: %q; want %q", err, want)
		}
	}
	if got := target.Take(); len(got) != 0 {
		t.Errorf("sent on: %v", got)
	}
}

// TestRefusedWithoutMessage checks that an answer without a message gives
// the status alone.
func TestRefusedWithoutMessage(t *testing.T) {
	_, address := fake(t, http.StatusForbidden, "")
	_, err := Post(t.Context(), &http.Client{}, call(address))
	if err == nil || err.Error() != "403 Forbidden" {
		t.Errorf("Post: %v; want 403 Forbidden", err)
	}
}

// TestRefusedAndUnreadable checks that a refusal whose answer cannot be read
// gives both, and still its status.
func TestRefusedAndUnreadable(t *testing.T) {
	cut := errors.New("cut short")
	client := &http.Client{Transport: transport(
		func(*http.Request) (*http.Response, error) {
			return &http.Response{
				Status:     "401 Unauthorized",
				StatusCode: http.StatusUnauthorized,
				Body: io.NopCloser(io.MultiReader(
					strings.NewReader("no"), failing{cut},
				)),
			}, nil
		},
	)}
	_, err := Post(t.Context(), client, call("http://127.0.0.1"))
	_, ok := errors.AsType[*StatusError](err)
	want := "401 Unauthorized: no\ncut short"
	if !ok || !errors.Is(err, cut) || err.Error() != want {
		t.Errorf("Post: %v; want %q", err, want)
	}
}

// failing is a reader that fails with its error.
type failing struct{ err error }

func (f failing) Read([]byte) (int, error) { return 0, f.err }

// TestRequestError checks that an error from sending the request hides the
// token, and that one without it is returned as it is.
func TestRequestError(t *testing.T) {
	for cause, want := range map[error]string{
		errors.New("proxy refused " + token): "proxy refused ***",
		context.Canceled:                     "context canceled",
	} {
		client := &http.Client{Transport: transport(
			func(*http.Request) (*http.Response, error) { return nil, cause },
		)}
		_, err := Post(t.Context(), client, call("http://127.0.0.1"))
		if err == nil || !strings.HasSuffix(err.Error(), ": "+want) ||
			strings.Contains(err.Error(), token) {
			t.Errorf("Post: %v; want ...: %s", err, want)
		}
		if !strings.Contains(cause.Error(), token) && !errors.Is(err, cause) {
			t.Errorf("Post: %v does not wrap %v", err, cause)
		}
	}
}

// TestBadAddress checks that an address that is refused, or that cannot be
// built into a request, sends nothing, and that the error repeats neither the
// address nor Go's error.
func TestBadAddress(t *testing.T) {
	client := &http.Client{Transport: transport(
		func(req *http.Request) (*http.Response, error) {
			t.Errorf("sent a request to %s", req.URL)
			return nil, errors.New("sent")
		},
	)}
	refused := call("")
	unbuildable := call("http://127.0.0.1")
	unbuildable.Path = "/%zz"
	for _, address := range []string{
		"", "127.0.0.1", "ftp://host", "http://:8080", "http://user@host",
		"http://host?q=1", "http://host#f", "http://host:port", "http://a b",
	} {
		refused.Address = address
		if _, err := Host(address); !errors.Is(err, ErrAddress) {
			t.Errorf("Host(%q): %v", address, err)
		}
		_, err := Post(t.Context(), client, refused)
		if err == nil || err.Error() != "is not a web address" {
			t.Errorf("Post to %q: %v", address, err)
		}
	}
	_, err := Post(t.Context(), client, unbuildable)
	if !errors.Is(err, ErrAddress) {
		t.Errorf("Post to a path that cannot be parsed: %v", err)
	}
}

func TestHost(t *testing.T) {
	for address, want := range map[string]string{
		"https://api.github.com":  "api.github.com",
		"HTTP://127.0.0.1:8080/x": "127.0.0.1",
		"http://[::1]:8080":       "::1",
	} {
		if got, err := Host(address); err != nil || got != want {
			t.Errorf("Host(%q) = %q, %v; want %q", address, got, err, want)
		}
	}
}
