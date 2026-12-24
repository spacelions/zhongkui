package github

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestNew checks that a client gives up on a call after 30 seconds, so a
// stalled connection cannot hang zk. Waiting that long on a stalled fake
// would slow every run, so the test reads the client's setting instead.
func TestNew(t *testing.T) {
	if got := New("http://127.0.0.1").http.Timeout; got != 30*time.Second {
		t.Errorf("New gives up after %v, want 30s", got)
	}
}

// recorder answers every request with 201 Created and notes its address,
// so nothing leaves the machine.
type recorder struct{ addresses []string }

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.addresses = append(r.addresses, req.URL.String())
	return &http.Response{
		StatusCode: http.StatusCreated, Body: http.NoBody,
	}, nil
}

// TestUnencodableBody checks that a call whose value cannot be sent as JSON
// fails and sends nothing.
func TestUnencodableBody(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	client := New("")
	sent := &recorder{}
	client.http.Transport = sent
	err := client.post(t.Context(), "owner/name", "/check-runs", func() {})
	want := "encoding the request: json: unsupported type: func()"
	if err == nil || err.Error() != want {
		t.Errorf("post with a func: %v; want %q", err, want)
	}
	if len(sent.addresses) != 0 {
		t.Errorf("post with a func called %v, want nothing", sent.addresses)
	}
}

// answer answers every request with its status and body.
type answer struct {
	status int
	body   io.ReadCloser
}

func (a answer) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: a.status, Body: a.body}, nil
}

var (
	errRead  = errors.New("cannot read")
	errClose = errors.New("cannot close")
)

// broken is the body of an answer that can be neither read nor closed.
type broken struct{ read, close error }

func (b broken) Read([]byte) (int, error) { return 0, b.read }

func (b broken) Close() error { return b.close }

// TestUnreadableAnswer checks that a call fails with both errors when
// GitHub's answer can be neither read to its end nor closed, even after 201
// Created.
func TestUnreadableAnswer(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	client := New("")
	body := broken{read: errRead, close: errClose}
	client.http.Transport = answer{status: http.StatusCreated, body: body}
	err := client.CreateCheckRun(t.Context(), "owner/name", failed)
	want := "creating the check run: cannot read\ncannot close"
	if err == nil || err.Error() != want ||
		!errors.Is(err, errRead) || !errors.Is(err, errClose) {
		t.Errorf("CreateCheckRun with an unreadable answer: %v; want %q",
			err, want)
	}
}

// TestUnreadableAnswerWithToken checks that the token is not repeated when
// the error from reading or closing GitHub's answer holds it, as one that
// quotes a malformed trailer line can.
func TestUnreadableAnswerWithToken(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	client := New("")
	echo := errors.New("malformed line: Bearer " + testToken)
	for _, body := range []broken{
		{read: echo, close: errClose},
		{read: errRead, close: echo},
	} {
		client.http.Transport = answer{status: http.StatusCreated, body: body}
		err := client.CreateCheckRun(t.Context(), "owner/name", failed)
		if err == nil || strings.Contains(err.Error(), testToken) ||
			!strings.Contains(err.Error(), "malformed line: Bearer ***") {
			t.Errorf("CreateCheckRun with the token in its answer: %v", err)
		}
	}
}

// TestAcceptedAddress checks that without an address a client calls GitHub's
// public one, and that a scheme in capitals and an IPv6 host are accepted.
func TestAcceptedAddress(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	const public = "https://api.github.com"
	for address, called := range map[string]string{
		"":                       public,
		"HTTPS://api.github.com": public,
		"http://[::1]:8080":      "http://[::1]:8080",
	} {
		client := New(address)
		sent := &recorder{}
		client.http.Transport = sent
		err := client.CreateCheckRun(t.Context(), "owner/name", failed)
		if err != nil {
			t.Fatalf("CreateCheckRun at %q: %v", address, err)
		}
		want := []string{called + "/repos/owner/name/check-runs"}
		if !slices.Equal(sent.addresses, want) {
			t.Errorf("New(%q) called %v, want %v", address, sent.addresses, want)
		}
	}
}

// TestDottedRepository checks that a name may start with a dot, as .github
// does, and hold hyphens and dots: only a part made of dots alone is refused.
func TestDottedRepository(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	_, client := fakeGitHub(t, http.StatusCreated, "{}")
	const repo = ".my-owner.1/.my-repo.2"
	err := client.CreateCheckRun(t.Context(), repo, failed)
	if err != nil {
		t.Errorf("CreateCheckRun for %s: %v", repo, err)
	}
}

// TestZeroValue checks that a client that New did not make returns an
// error and does not panic.
func TestZeroValue(t *testing.T) {
	err := Client{}.CreateCheckRun(t.Context(), "owner/name", failed)
	want := "creating the check run: the GitHub client was not made with New"
	if err == nil || err.Error() != want {
		t.Errorf("Client{}.CreateCheckRun: %v; want %q", err, want)
	}
}
