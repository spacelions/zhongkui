package client

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// roundTrip is an http.RoundTripper that a test writes as a function, so
// that nothing leaves the machine.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

// responded returns a response with status and body.
func responded(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestDefaultAddress(t *testing.T) {
	c := New("")
	var url string
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		url = r.URL.String()
		return responded(200, `{"data":{"viewer":{"name":"Ada"}}}`), nil
	})
	user, err := c.Viewer(t.Context(), "a-key")
	if err != nil || user.Name != "Ada" ||
		url != "https://api.linear.app/graphql" {
		t.Errorf("Viewer = %v, %v at %q", user, err, url)
	}
}

// TestBadSettings checks that a client not made with New and an empty key
// send nothing.
func TestBadSettings(t *testing.T) {
	_, err := Client{}.Viewer(t.Context(), "a-key")
	want := "the Linear client was not made with New"
	if err == nil || err.Error() != want {
		t.Errorf("Viewer of a zero Client: %v", err)
	}
	c := New("")
	c.http.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		t.Error("an empty key was sent")
		return responded(200, "{}"), nil
	})
	_, err = c.Viewer(t.Context(), "")
	if err == nil || err.Error() != "no Linear key was given" {
		t.Errorf("Viewer with an empty key: %v", err)
	}
}

// TestKeyWithLineBreak checks that Go's error for a key that cannot go in a
// header does not repeat the key.
func TestKeyWithLineBreak(t *testing.T) {
	server := httptest.NewServer(testutil.NewFakeAPI(200, "{}"))
	defer server.Close()
	_, err := New(server.URL).Viewer(t.Context(), "secret\nkey")
	if err == nil || strings.Contains(err.Error(), "secret") ||
		!strings.Contains(err.Error(), "Authorization") {
		t.Errorf("Viewer: %v", err)
	}
}

func TestResponses(t *testing.T) {
	const start = "asking Linear whose key it is: "
	api := testutil.NewFakeAPI(200, "{}")
	server := httptest.NewServer(api)
	defer server.Close()
	// A trailing slash is dropped.
	client := New(server.URL + "/")
	for _, c := range []struct {
		status     int
		body, want string
	}{
		{200, "not JSON", start + "the response is not Linear's JSON"},
		{200, "{}", start + "the response names no user"},
		{
			200, `{"errors":[{"message":"no a-key here"}]}`,
			start + "no *** here",
		},
		{
			500, `{"errors":[{"message":"a-key broke"}]}`,
			start + "500 Internal Server Error: *** broke",
		},
		{503, "not JSON", start + "503 Service Unavailable"},
		{403, "{}", start + "403 Forbidden"},
	} {
		api.Respond(c.status, c.body)
		_, err := client.Viewer(t.Context(), "a-key")
		if err == nil || err.Error() != c.want {
			t.Errorf("%d %s: %v, want %q", c.status, c.body, err, c.want)
		}
		if requests := api.Take(); len(requests) != 1 ||
			requests[0].URI != "/graphql" {
			t.Errorf("%d %s: requests %v", c.status, c.body, requests)
		}
	}
	api.Respond(401, "{}")
	_, err := client.Viewer(t.Context(), "a-key")
	if !errors.Is(err, ErrRefused) {
		t.Errorf("401: %v, want ErrRefused", err)
	}
}
