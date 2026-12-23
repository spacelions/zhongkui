package github

import (
	"net/http"
	"slices"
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

// TestDefaultAddress checks that without an address a client calls GitHub's
// public one.
func TestDefaultAddress(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	client := New("")
	sent := &recorder{}
	client.http.Transport = sent
	err := client.CreateCheckRun(t.Context(), "owner/name", failed)
	if err != nil {
		t.Fatalf("CreateCheckRun: %v", err)
	}
	want := []string{"https://api.github.com/repos/owner/name/check-runs"}
	if !slices.Equal(sent.addresses, want) {
		t.Errorf("the client called %v, want %v", sent.addresses, want)
	}
}

// TestDottedRepository checks that a name may start with a dot, as .github
// does: only a part made of dots alone is refused.
func TestDottedRepository(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	_, client := fakeGitHub(t, http.StatusCreated, "{}")
	err := client.CreateCheckRun(t.Context(), ".owner/.github", failed)
	if err != nil {
		t.Errorf("CreateCheckRun for .owner/.github: %v", err)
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
