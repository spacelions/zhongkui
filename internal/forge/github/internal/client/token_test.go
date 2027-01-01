package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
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

// TestServiceTokenFromGhAlone checks that the background service's client uses
// no token of the environment, and leaves none there for gh, while the
// terminal's client uses GITHUB_TOKEN.
func TestServiceTokenFromGhAlone(t *testing.T) {
	work := t.TempDir()
	t.Setenv("WORK", work)
	for _, name := range []string{
		"GITHUB_TOKEN", "GH_TOKEN",
		"GITHUB_ENTERPRISE_TOKEN", "GH_ENTERPRISE_TOKEN",
	} {
		t.Setenv(name, "token-from-env")
	}
	// This gh notes what it is given of them.
	testutil.FakeProgram(t, "gh", "#!/bin/sh\n"+
		`echo "${GITHUB_TOKEN-}${GH_TOKEN-}${GITHUB_ENTERPRISE_TOKEN-}`+
		`${GH_ENTERPRISE_TOKEN-}" > "$WORK/given"`+"\n"+
		"echo token-from-gh\n")
	api, terminal := fakeGitHub(t, http.StatusCreated, "{}")
	for _, c := range []struct {
		client Client
		want   string
	}{
		{NewForService(terminal.baseURL), "Bearer token-from-gh"},
		{terminal, "Bearer token-from-env"},
	} {
		err := c.client.CreateCheckRun(t.Context(), "owner/name", failed)
		if err != nil {
			t.Fatal(err)
		}
		requests := api.Take()
		if len(requests) != 1 ||
			requests[0].Header.Get("Authorization") != c.want {
			t.Error(requests, "want", c.want)
		}
	}
	checkLog(t, filepath.Join(work, "given"), "\n")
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

// refusedBody is GitHub's response to a token that it refuses.
const refusedBody = `{"message": "Bad credentials"}`

// refused is the error for a call that GitHub refuses so.
const refused = "creating the check run: 401 Unauthorized: Bad credentials"

// sent returns the Authorization header of each request.
func sent(requests []testutil.Request) []string {
	var headers []string
	for _, r := range requests {
		headers = append(headers, r.Header.Get("Authorization"))
	}
	return headers
}

// checkSent checks the tokens that GitHub got since the last check.
func checkSent(t *testing.T, api *testutil.FakeAPI, tokens ...string) {
	t.Helper()
	var want []string
	for _, token := range tokens {
		want = append(want, "Bearer "+token)
	}
	if got := sent(api.Take()); !slices.Equal(got, want) {
		t.Errorf("GitHub got %q, want %q", got, want)
	}
}

// TestTokenRenewed checks that a refused request is sent once more with a new
// token, and that later calls use the new one without asking gh again.
func TestTokenRenewed(t *testing.T) {
	log := fakeGh(t, "old-token new-token newer-token")
	api, client := fakeGitHub(t, http.StatusCreated, "{}")
	api.RespondOnce(http.StatusUnauthorized, refusedBody)
	for range 2 {
		err := client.CreateCheckRun(t.Context(), "owner/name", failed)
		if err != nil {
			t.Fatalf("CreateCheckRun: %v", err)
		}
	}
	checkSent(t, api, "old-token", "new-token", "new-token")
	checkLog(t, log, ghLog+ghLog)
}

// TestTokenRefusedTwice checks that a call tries once more only: the second
// refusal is its error.
func TestTokenRefusedTwice(t *testing.T) {
	log := fakeGh(t, "old-token new-token newer-token")
	api, client := fakeGitHub(t, http.StatusUnauthorized, refusedBody)
	err := client.CreateCheckRun(t.Context(), "owner/name", failed)
	if err == nil || err.Error() != refused {
		t.Errorf("CreateCheckRun: %v; want %q", err, refused)
	}
	checkSent(t, api, "old-token", "new-token")
	checkLog(t, log, ghLog+ghLog)
}

// TestTokenSameAgain checks that the token that was refused is not sent
// again, whether it comes from gh or from GITHUB_TOKEN.
func TestTokenSameAgain(t *testing.T) {
	for _, env := range []string{"", "same-token"} {
		log := fakeGh(t, "same-token")
		t.Setenv("GITHUB_TOKEN", env)
		api, client := fakeGitHub(t, http.StatusUnauthorized, refusedBody)
		err := client.CreateCheckRun(t.Context(), "owner/name", failed)
		if err == nil || err.Error() != refused {
			t.Errorf("CreateCheckRun: %v; want %q", err, refused)
		}
		checkSent(t, api, "same-token")
		if env == "" {
			checkLog(t, log, ghLog+ghLog)
		}
	}
}

// TestTokenOnlyUnauthorized checks that no other refusal is tried again.
func TestTokenOnlyUnauthorized(t *testing.T) {
	log := fakeGh(t, "old-token new-token")
	api, client := fakeGitHub(t, http.StatusForbidden, refusedBody)
	err := client.CreateCheckRun(t.Context(), "owner/name", failed)
	want := "creating the check run: 403 Forbidden: Bad credentials"
	if err == nil || err.Error() != want {
		t.Errorf("CreateCheckRun: %v; want %q", err, want)
	}
	checkSent(t, api, "old-token")
	checkLog(t, log, ghLog)
}

// TestTokenRenewalFails checks that a call that cannot get the token again
// gives both reasons, and that no token is kept then.
func TestTokenRenewalFails(t *testing.T) {
	log := fakeGh(t, "old-token")
	api, client := fakeGitHub(t, http.StatusCreated, "{}")
	err := client.CreateCheckRun(t.Context(), "owner/name", failed)
	if err != nil {
		t.Fatalf("CreateCheckRun: %v", err)
	}
	t.Setenv("FAKE_GH_TOKEN", "")
	api.RespondOnce(http.StatusUnauthorized, refusedBody)
	err = client.CreateCheckRun(t.Context(), "owner/name", failed)
	want := refused + "; getting the token again: no GitHub token: " +
		"GITHUB_TOKEN is not set, and gh auth token failed: exit status 1"
	if err == nil || err.Error() != want {
		t.Errorf("CreateCheckRun: %v; want %q", err, want)
	}
	checkSent(t, api, "old-token", "old-token")
	t.Setenv("FAKE_GH_TOKEN", "new-token")
	err = client.CreateCheckRun(t.Context(), "owner/name", failed)
	if err != nil {
		t.Fatalf("CreateCheckRun after logging in: %v", err)
	}
	checkSent(t, api, "new-token")
	checkLog(t, log, ghLog+ghLog+ghLog)
}

// TestTokenRenewalInterrupted checks that canceling the context while gh
// gets the token again keeps the cause.
func TestTokenRenewalInterrupted(t *testing.T) {
	fifos(t, "alive", "never")
	t.Setenv("GITHUB_TOKEN", "")
	// The second time, gh holds alive open for writing and waits until it is
	// killed: nothing ever opens never for writing.
	testutil.FakeProgram(t, "gh", "#!/bin/sh\n"+
		"if [ -e asked ]; then exec 3>alive; read -r line <never; fi\n"+
		": >asked\n"+
		"echo old-token\n")
	_, client := fakeGitHub(t, http.StatusUnauthorized, refusedBody)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- client.CreateCheckRun(ctx, "owner/name", failed)
	}()
	// Opening a FIFO waits for its other end, so alive opens once gh waits.
	opened := make(chan error, 1)
	go func() {
		alive, err := os.Open("alive")
		if err == nil {
			err = alive.Close()
		}
		opened <- err
	}()
	select {
	case err := <-opened:
		if err != nil {
			t.Fatal(err)
		}
	case err := <-done:
		t.Fatalf("CreateCheckRun returned before gh ran again: %v", err)
	}
	cancel()
	err := <-done
	want := refused + "; getting the token again: " +
		"gh auth token was interrupted: context canceled"
	if !errors.Is(err, context.Canceled) || err.Error() != want {
		t.Errorf("CreateCheckRun, canceled: %v; want %q", err, want)
	}
}

// meanwhile refuses the first request, after putting a newer token in the
// client, as another call that was refused at the same moment does.
type meanwhile struct {
	source *tokenSource
	tokens []string
}

func (m *meanwhile) RoundTrip(req *http.Request) (*http.Response, error) {
	m.tokens = append(m.tokens, req.Header.Get("Authorization"))
	status := http.StatusCreated
	if len(m.tokens) == 1 {
		m.source.token = "another-token"
		status = http.StatusUnauthorized
	}
	return &http.Response{StatusCode: status, Body: http.NoBody}, nil
}

// TestTokenRenewedByAnother checks that a call refused with a token that
// another call has already replaced uses the new one without asking gh.
func TestTokenRenewedByAnother(t *testing.T) {
	log := fakeGh(t, "old-token new-token")
	client := New("http://127.0.0.1")
	transport := &meanwhile{source: client.token}
	client.http.Transport = transport
	err := client.CreateCheckRun(t.Context(), "owner/name", failed)
	if err != nil {
		t.Fatalf("CreateCheckRun: %v", err)
	}
	want := []string{"Bearer old-token", "Bearer another-token"}
	if !slices.Equal(transport.tokens, want) {
		t.Errorf("sent %q, want %q", transport.tokens, want)
	}
	checkLog(t, log, ghLog)
}
