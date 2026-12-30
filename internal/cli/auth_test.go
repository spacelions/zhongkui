package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/spacelions/zhongkui/internal/auth"
	"github.com/spacelions/zhongkui/internal/keychain"
	"github.com/spacelions/zhongkui/internal/testutil"
	"github.com/spacelions/zhongkui/internal/tracker"
)

// TestMain puts the fake security, gh and launchctl first on PATH before any
// test runs, so none can reach the machine's own keychain or login, or start a
// real agent.
func TestMain(m *testing.M) {
	os.Exit(testutil.RunWithFakes(m))
}

// failingWriter is a standard output that cannot be written to.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("broken pipe")
}

// fakeUsers implements auth.Users for CLI tests without importing the adapter.
type fakeUsers struct{ refused bool }

func (f fakeUsers) Of(context.Context, string) (tracker.User, error) {
	if f.refused {
		return tracker.User{}, tracker.ErrRefused
	}
	return tracker.User{Name: "Ada"}, nil
}

// execute runs zk auth with args, stdin and stdout against a fake user lookup
// and returns standard error and the command's error.
func execute(
	t *testing.T, status int, stdin io.Reader, stdout io.Writer,
	args ...string,
) (string, error) {
	t.Helper()
	var stderr bytes.Buffer
	err := Execute(t.Context(), Options{
		Args:   append([]string{"auth"}, args...),
		Stdin:  stdin,
		Stdout: stdout,
		Stderr: &stderr,
		Auth:   auth.New(keychain.Keychain{}, fakeUsers{refused: status == 401}, ""),
	})
	return stderr.String(), err
}

// TestCanceledRead checks that login gives up reading standard input when the
// context is canceled, as Ctrl-C does.
func TestCanceledRead(t *testing.T) {
	reader, writer := io.Pipe()
	defer func() { _ = writer.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	done := make(chan error, 1)
	go func() {
		done <- Execute(ctx, Options{
			Args:   []string{"auth", "login", "linear", "--with-token"},
			Stdin:  reader,
			Stdout: io.Discard,
			Stderr: io.Discard,
		})
	}()
	var err error
	select {
	case err = <-done:
	case <-time.After(time.Minute):
		t.Fatal("login is still waiting for standard input")
	}
	if !errors.Is(err, context.Canceled) || !strings.HasPrefix(err.Error(),
		"reading the key from standard input was interrupted: ") {
		t.Errorf("login: %v", err)
	}
}

func TestUnreadableInput(t *testing.T) {
	stdin := iotest.ErrReader(errors.New("input gone"))
	_, err := execute(t, 200, stdin, io.Discard,
		"login", "linear", "--with-token")
	want := "reading the key from standard input: input gone"
	if err == nil || err.Error() != want {
		t.Errorf("login: %v, want %q", err, want)
	}
}

// TestNoInput checks that a nil Stdin is empty input, not the process's own.
func TestNoInput(t *testing.T) {
	_, err := execute(t, 200, nil, io.Discard,
		"login", "linear", "--with-token")
	if err == nil || err.Error() != "no key on standard input" {
		t.Errorf("login: %v", err)
	}
}

// TestUnwritableOutput checks that a command that cannot write its result
// fails, and that status still says by its error that a key was refused.
func TestUnwritableOutput(t *testing.T) {
	t.Setenv("WORK", t.TempDir())
	login := []string{"login", "linear", "--with-token"}
	for _, args := range [][]string{
		login, {"status"}, {"logout", "linear"},
	} {
		_, err := execute(t, 200, strings.NewReader("a-key"),
			failingWriter{}, args...)
		if err == nil || err.Error() != "broken pipe" {
			t.Errorf("zk auth %v: %v", args, err)
		}
	}
	_, err := execute(t, 200, strings.NewReader("a-key"), io.Discard, login...)
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := execute(t, 401, nil, failingWriter{}, "status")
	if !errors.Is(err, ErrChecksFailed) ||
		!strings.Contains(stderr, "cannot write the status") {
		t.Errorf("status of a refused key: %v, stderr %q", err, stderr)
	}
}
