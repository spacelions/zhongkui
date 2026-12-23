package github

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// fakeGh leaves GITHUB_TOKEN empty and puts a fake gh first on PATH that
// prints token for the fake GitHub's host, or has no login when token is
// empty. It returns the file in which the fake notes its arguments.
func fakeGh(t *testing.T, token string) string {
	t.Helper()
	work := t.TempDir()
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("WORK", work)
	t.Setenv("FAKE_GH_TOKEN", token)
	t.Setenv("FAKE_GH_HOSTS", "127.0.0.1")
	// The user's own GH_HOST, which must not decide.
	t.Setenv("GH_HOST", "github.example.invalid")
	testutil.FakeProgram(t, "gh", testutil.FakeGh)
	return filepath.Join(work, "gh.log")
}

// ghLog is what the fake gh notes each time it is asked for the token.
const ghLog = "auth token GH_HOST=127.0.0.1\n"

// checkLog checks that the fake gh ran just as often as want says.
func checkLog(t *testing.T, log, want string) {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != want {
		t.Errorf("gh.log:\n%s\nwant:\n%s", data, want)
	}
}

// TestTokenFetchedOnce checks that two requests from one client, the second
// through a copy of it, get the token once.
func TestTokenFetchedOnce(t *testing.T) {
	log := fakeGh(t, "token-from-gh")
	api, client := fakeGitHub(t, http.StatusCreated, "{}")
	second := client
	for _, c := range []Client{client, second} {
		if err := c.CreateCheckRun(t.Context(), "owner/name", failed); err != nil {
			t.Fatalf("CreateCheckRun: %v", err)
		}
	}
	requests := api.Take()
	if len(requests) != 2 {
		t.Fatalf("GitHub got %d requests, want 2", len(requests))
	}
	for _, r := range requests {
		if got := r.Header.Get("Authorization"); got != "Bearer token-from-gh" {
			t.Errorf("Authorization = %q", got)
		}
	}
	checkLog(t, log, ghLog)
}

// TestTokenFailureNotKept checks that a call after a failed one asks gh
// again.
func TestTokenFailureNotKept(t *testing.T) {
	log := fakeGh(t, "")
	api, client := fakeGitHub(t, http.StatusCreated, "{}")
	err := client.CreateCheckRun(t.Context(), "owner/name", failed)
	if err == nil {
		t.Fatal("CreateCheckRun without a login: no error")
	}
	t.Setenv("FAKE_GH_TOKEN", "token-from-gh")
	err = client.CreateCheckRun(t.Context(), "owner/name", failed)
	if err != nil {
		t.Fatalf("CreateCheckRun after logging in: %v", err)
	}
	if requests := api.Take(); len(requests) != 1 {
		t.Errorf("GitHub got %d requests, want 1", len(requests))
	}
	checkLog(t, log, ghLog+ghLog)
}

// TestTokenPublicAddress checks that without an address gh is asked for
// github.com, not for the API's own host name. Nothing leaves the machine.
func TestTokenPublicAddress(t *testing.T) {
	log := fakeGh(t, "token-from-gh")
	t.Setenv("FAKE_GH_HOSTS", "github.com")
	client := New("")
	client.http.Transport = &recorder{}
	err := client.CreateCheckRun(t.Context(), "owner/name", failed)
	if err != nil {
		t.Fatalf("CreateCheckRun: %v", err)
	}
	checkLog(t, log, "auth token GH_HOST=github.com\n")
}

// TestNoToken checks the whole error when gh gives no token. Nothing that
// gh printed is in it.
func TestNoToken(t *testing.T) {
	const start = "creating the check run: no GitHub token: " +
		"GITHUB_TOKEN is not set, and gh auth token "
	tests := map[string]struct {
		// script is the fake gh; without one there is no gh at all.
		script string
		want   string
	}{
		"missing": {
			want: start + `failed: exec: "gh": executable file not found in $PATH`,
		},
		"fails": {
			script: "#!/bin/sh\necho secret\necho secret >&2\nexit 4\n",
			want:   start + "failed: exit status 4",
		},
		"prints nothing": {
			script: "#!/bin/sh\nprintf '\\n'\necho secret >&2\n",
			want:   start + "printed nothing",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GITHUB_TOKEN", "")
			if tt.script == "" {
				t.Setenv("PATH", t.TempDir())
			} else {
				testutil.FakeProgram(t, "gh", tt.script)
			}
			api, client := fakeGitHub(t, http.StatusCreated, "{}")
			err := client.CreateCheckRun(t.Context(), "owner/name", failed)
			if err == nil || err.Error() != tt.want {
				t.Errorf("CreateCheckRun: %v; want %q", err, tt.want)
			}
			if requests := api.Take(); len(requests) != 0 {
				t.Errorf("GitHub got %d requests, want none", len(requests))
			}
		})
	}
}

// TestTokenWithLineBreak checks that a token that cannot go in a header is
// not repeated in the error.
func TestTokenWithLineBreak(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	testutil.FakeProgram(t, "gh", "#!/bin/sh\nprintf 'first\\nsecond\\n'\n")
	server, client := fakeGitHub(t, http.StatusCreated, "{}")
	err := client.CreateCheckRun(t.Context(), "owner/name", failed)
	want := `creating the check run: Post "` + client.baseURL +
		`/repos/owner/name/check-runs": ` +
		`net/http: invalid header field value for "Authorization"`
	if err == nil || err.Error() != want {
		t.Errorf("CreateCheckRun: %v; want %q", err, want)
	}
	if requests := server.Take(); len(requests) != 0 {
		t.Errorf("GitHub got %d requests, want none", len(requests))
	}
}

// fifos makes a temporary directory the current one, with a FIFO for each
// name in it.
func fifos(t *testing.T, names ...string) {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, name := range names {
		if err := syscall.Mkfifo(name, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestTokenInterrupted checks that canceling the context while gh runs, as
// Ctrl-C does, gives an error and ends the processes that gh started.
func TestTokenInterrupted(t *testing.T) {
	fifos(t, "alive", "never")
	t.Setenv("GITHUB_TOKEN", "")
	// gh's child holds alive open for writing and waits until it is killed:
	// nothing ever opens never for writing.
	testutil.FakeProgram(t, "gh", "#!/bin/sh\n"+
		"sh -c 'exec 3>alive; read -r line <never' &\n"+
		"wait\n")
	_, client := fakeGitHub(t, http.StatusCreated, "{}")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- client.CreateCheckRun(ctx, "owner/name", failed)
	}()
	// Opening a FIFO waits for its other end, so alive opens once gh's child
	// runs. A call that returns before that fails the test.
	var alive *os.File
	opened := make(chan error, 1)
	go func() {
		var err error
		alive, err = os.Open("alive")
		opened <- err
	}()
	select {
	case err := <-opened:
		if err != nil {
			t.Fatal(err)
		}
	case err := <-done:
		t.Fatalf("CreateCheckRun returned before gh's child ran: %v", err)
	}
	defer func() { _ = alive.Close() }()
	cancel()
	err := <-done
	want := "creating the check run: " +
		"gh auth token was interrupted: context canceled"
	if !errors.Is(err, context.Canceled) || err.Error() != want {
		t.Errorf("CreateCheckRun, canceled: %v; want %q", err, want)
	}
	// Reading ends once no process holds the FIFO open.
	ended := make(chan error, 1)
	go func() {
		_, err := io.ReadAll(alive)
		ended <- err
	}()
	select {
	case err := <-ended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the process that gh started still runs")
	}
}

// TestTokenPipeHeldOpen checks that a call does not wait for a process that
// gh leaves behind holding its output. It takes the five seconds that the
// call waits for one.
func TestTokenPipeHeldOpen(t *testing.T) {
	fifos(t, "release")
	t.Setenv("GITHUB_TOKEN", "")
	testutil.FakeProgram(t, "gh", "#!/bin/sh\n"+
		"echo token-from-gh\n"+
		"sh -c 'read -r line <release' &\n")
	_, client := fakeGitHub(t, http.StatusCreated, "{}")
	// Opened for reading and writing, release opens and takes the line at the
	// end without waiting for the other process. So a call that returns early,
	// even before gh ran, fails the test instead of hanging it.
	release, err := os.OpenFile("release", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = release.Close() }()
	done := make(chan error, 1)
	go func() {
		done <- client.CreateCheckRun(t.Context(), "owner/name", failed)
	}()
	select {
	case err := <-done:
		want := "creating the check run: no GitHub token: " +
			"GITHUB_TOKEN is not set, and gh auth token failed: " +
			"exec: WaitDelay expired before I/O complete"
		if err == nil || err.Error() != want {
			t.Errorf("CreateCheckRun: %v; want %q", err, want)
		}
	case <-time.After(30 * time.Second):
		t.Error("CreateCheckRun still waits for the process that gh left")
	}
	// Let the process that was left behind finish.
	if _, err := release.WriteString("done\n"); err != nil {
		t.Fatal(err)
	}
}
