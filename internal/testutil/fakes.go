package testutil

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// WithFakes runs run with FakeSecurity, FakeGh, FakeLaunchctl and FakeAgy
// first on PATH and WORK unset, so a TestMain can finish its own setup before
// calling m.Run. When a fake cannot be put on PATH, it does not call run and
// returns 1.
func WithFakes(run func() int) int {
	dir, err := os.MkdirTemp("", "zk-fakes-")
	if err != nil {
		return reportSetup(err)
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			reportSetup(err)
		}
	}()
	for name, script := range map[string]string{
		"security": FakeSecurity, "gh": FakeGh,
		"launchctl": FakeLaunchctl, "agy": FakeAgy,
		"sandbox-exec": FakeSandboxExec,
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			return reportSetup(err)
		}
	}
	// An empty entry in PATH would mean the current directory. dir stays as
	// it is: the deferred removal takes it.
	search := dir
	if old := os.Getenv("PATH"); old != "" {
		search += string(os.PathListSeparator) + old
	}
	if err := os.Setenv("PATH", search); err != nil {
		return reportSetup(err)
	}
	if err := os.Unsetenv("WORK"); err != nil {
		return reportSetup(err)
	}
	return run()
}

// RunWithFakes is the body of a TestMain: it runs m's tests with FakeSecurity,
// FakeGh, FakeLaunchctl and FakeAgy first on PATH, so that not even a test
// that forgets to fake one of them can run the real one, and returns the exit
// code. It unsets WORK, which each test that uses a fake sets to a directory
// of its own. When a fake cannot be put on PATH, it runs no test.
func RunWithFakes(m *testing.M) int {
	return WithFakes(m.Run)
}

// reportSetup writes why the fakes could not be set up, or removed, and
// returns the exit code for it; TestMain has no *testing.T.
func reportSetup(err error) int {
	_, _ = fmt.Fprintln(os.Stderr, "setting up the fakes:", err)
	return 1
}
