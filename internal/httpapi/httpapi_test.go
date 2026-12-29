package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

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

// TestUnencodableBody checks that a call whose value cannot be sent as JSON
// fails and sends nothing.
func TestUnencodableBody(t *testing.T) {
	api, address := fake(t, http.StatusOK, "{}")
	unencodable := call(address)
	unencodable.Body = func() {}
	_, err := Post(t.Context(), &http.Client{}, unencodable)
	want := "encoding the request: json: unsupported type: func()"
	if err == nil || err.Error() != want {
		t.Errorf("Post with a func: %v; want %q", err, want)
	}
	if requests := api.Take(); len(requests) != 0 {
		t.Errorf("Post with a func sent %v, want nothing", requests)
	}
}

var (
	errRead  = errors.New("cannot read")
	errClose = errors.New("cannot close")
)

// broken is the body of an answer that can be neither read nor closed.
type broken struct{ read, close error }

func (b broken) Read([]byte) (int, error) { return 0, b.read }

func (b broken) Close() error { return b.close }

// answering is a client whose every answer is 200 with body.
func answering(body io.ReadCloser) *http.Client {
	return &http.Client{Transport: transport(
		func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
		},
	)}
}

// TestUnreadableAnswer checks that a call fails with both errors when the
// answer can be neither read to its end nor closed, even with the expected
// status.
func TestUnreadableAnswer(t *testing.T) {
	body := broken{read: errRead, close: errClose}
	_, err := Post(t.Context(), answering(body), call("http://127.0.0.1"))
	want := "cannot read\ncannot close"
	if err == nil || err.Error() != want ||
		!errors.Is(err, errRead) || !errors.Is(err, errClose) {
		t.Errorf("Post with an unreadable answer: %v; want %q", err, want)
	}
}

// TestUnreadableAnswerWithToken checks that the token is not repeated when
// the error from reading or closing the answer holds it, as one that quotes a
// malformed trailer line can.
func TestUnreadableAnswerWithToken(t *testing.T) {
	echo := errors.New("malformed line: Bearer " + token)
	for _, body := range []broken{
		{read: echo, close: errClose},
		{read: errRead, close: echo},
	} {
		_, err := Post(t.Context(), answering(body), call("http://127.0.0.1"))
		if err == nil || strings.Contains(err.Error(), token) ||
			!strings.Contains(err.Error(), "malformed line: Bearer ***") {
			t.Errorf("Post with the token in its answer: %v", err)
		}
	}
}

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

// TestCarried checks that an answer with the expected status that carries an
// error is one, with the message alone and the token hidden, and that any
// other is returned.
func TestCarried(t *testing.T) {
	_, address := fake(t, http.StatusOK, "limited "+token)
	for _, refused := range []bool{true, false} {
		c := call(address)
		c.Refused = func(answer []byte) (string, bool) {
			return string(answer), refused
		}
		answer, err := Post(t.Context(), &http.Client{}, c)
		if !refused {
			if err != nil || string(answer) != "limited ***" {
				t.Errorf("Post = %q, %v", answer, err)
			}
			continue
		}
		status, ok := errors.AsType[*StatusError](err)
		if answer != nil || !ok || status.StatusCode() != http.StatusOK ||
			err.Error() != "limited ***" {
			t.Errorf("Post = %q, %v", answer, err)
		}
	}
}

// TestRetryAt checks what a refusal, or an error that an answer carries, says
// about when to ask again.
func TestRetryAt(t *testing.T) {
	soon := time.Now().Add(time.Hour).Truncate(time.Second)
	reset := strconv.FormatInt(soon.Unix(), 10)
	late := strconv.FormatInt(soon.Add(25*time.Hour).Unix(), 10)
	past := strconv.FormatInt(soon.Add(-2*time.Hour).Unix(), 10)
	// after is how long from now the answer says, and at the time it names.
	for _, c := range []struct {
		header []string
		after  time.Duration
		at     time.Time
	}{
		{header: []string{"Retry-After", "90"}, after: 90 * time.Second},
		{header: []string{"Retry-After", "86400"}, after: 24 * time.Hour},
		{header: []string{"Retry-After", "86401"}},
		{header: []string{"Retry-After", "-1"}},
		{header: []string{"Retry-After", "Fri, 01 Jan 2027 00:00:00 GMT"}},
		{header: []string{
			"X-RateLimit-Remaining", "0", "X-RateLimit-Reset", reset,
		}, at: soon},
		{header: []string{
			"X-RateLimit-Remaining", "1", "X-RateLimit-Reset", reset,
		}},
		{header: []string{
			"X-RateLimit-Remaining", "0", "X-RateLimit-Reset", late,
		}},
		{header: []string{
			"X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "soon",
		}},
		{header: []string{
			"X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "0",
		}},
		{header: []string{
			"X-RateLimit-Remaining", "0", "X-RateLimit-Reset", past,
		}},
		{header: []string{
			"X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "-100000000000",
		}},
		{header: []string{
			"X-RateLimit-Remaining", "0",
			"X-RateLimit-Reset", "9223372036854775807",
		}},
		{},
	} {
		for _, status := range []int{http.StatusOK, http.StatusTooManyRequests} {
			before := time.Now()
			got := retryAtOf(t, status, c.header)
			ok := got.Equal(c.at)
			if c.after > 0 {
				ok = !got.Before(before.Add(c.after)) &&
					!got.After(time.Now().Add(c.after))
			}
			if !ok {
				t.Error(status, c.header, got)
			}
		}
	}
}

// retryAtOf returns RetryAt of the error for an answer with status and the
// headers, names and values in turn.
func retryAtOf(t *testing.T, status int, headers []string) time.Time {
	t.Helper()
	header := http.Header{}
	for i := 0; i < len(headers); i += 2 {
		header.Set(headers[i], headers[i+1])
	}
	client := &http.Client{Transport: transport(
		func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: status, Header: header,
				Body: io.NopCloser(strings.NewReader("no")),
			}, nil
		},
	)}
	c := call("http://127.0.0.1")
	c.Refused = func([]byte) (string, bool) { return "no", true }
	_, err := Post(t.Context(), client, c)
	refusal, ok := errors.AsType[*StatusError](err)
	if !ok {
		t.Fatal(err)
	}
	return refusal.RetryAt()
}

// TestWait checks that Wait backs off after a limit on requests or a server
// error, and after nothing else, that it gives when the server said to ask
// again, and that it finds a refusal that another error wraps.
func TestWait(t *testing.T) {
	for code, backOff := range map[int]bool{
		http.StatusTooManyRequests: true, http.StatusInternalServerError: true,
		http.StatusBadGateway: true, http.StatusServiceUnavailable: true,
		http.StatusBadRequest: false, http.StatusUnauthorized: false,
		http.StatusForbidden: false, http.StatusNotFound: false, 499: false,
		http.StatusMovedPermanently: false,
	} {
		refused := statusError(t, code, nil)
		until, got := Wait(fmt.Errorf("asking: %w", refused))
		if got != backOff || !until.IsZero() {
			t.Error(code, until, got)
		}
	}
	before := time.Now()
	until, backOff := Wait(statusError(t, http.StatusTooManyRequests,
		http.Header{"Retry-After": {"90"}}))
	if !backOff || until.Before(before.Add(90*time.Second)) ||
		until.After(time.Now().Add(90*time.Second)) {
		t.Error("asked to wait:", until, backOff)
	}
	// A wait that the server asks for counts without backing off too.
	until, backOff = Wait(statusError(t, http.StatusForbidden,
		http.Header{"Retry-After": {"90"}}))
	if backOff || until.Before(before.Add(90*time.Second)) {
		t.Error("asked to wait without backing off:", until, backOff)
	}
	for _, err := range []error{nil, errors.New("no"), ErrRedirect} {
		if until, backOff := Wait(err); backOff || !until.IsZero() {
			t.Error(err, until, backOff)
		}
	}
}

// statusError returns the error that Post returns for an answer with status
// and header.
func statusError(t *testing.T, status int, header http.Header) error {
	t.Helper()
	client := &http.Client{Transport: transport(
		func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: status, Header: header,
				Body: io.NopCloser(strings.NewReader("no")),
			}, nil
		},
	)}
	_, err := Post(t.Context(), client, call("http://127.0.0.1"))
	if _, ok := errors.AsType[*StatusError](err); !ok {
		t.Fatal(err)
	}
	return err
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
