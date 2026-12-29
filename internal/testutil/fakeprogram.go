// Package testutil holds helpers that tests share: FakeProgram puts a fake
// program first on PATH, WriteProgram writes a program that a test runs while
// other tests start processes, FakeNix and the scripts next to it stand in for
// nix and golangci-lint, FakeGh stands in for gh, FakeSecurity stands in for
// macOS's security, FakeLaunchctl stands in for launchctl, FakeAgy stands in
// for Antigravity's agy, FakeAPI stands in for an HTTP API, such as
// GitHub's, behind a local server, and FakeGitHub stands in for GitHub's
// GraphQL API as zk's poll asks it.
package testutil

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// FakeProgram puts a program named name first on PATH for the rest of the
// test: an executable file holding script, such as "#!/bin/sh\nexit 1\n",
// alone in a temporary directory.
func FakeProgram(t *testing.T, name, script string) {
	t.Helper()
	dir := t.TempDir()
	err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	// An empty entry in PATH would mean the current directory.
	path := dir
	if old := os.Getenv("PATH"); old != "" {
		path += string(os.PathListSeparator) + old
	}
	t.Setenv("PATH", path)
}

// WriteProgram writes data to the file name as os.WriteFile does, for a test
// that runs the file while other goroutines of its process may start
// processes: as a new file, after removing any file already there, and
// holding syscall.ForkLock for reading until the file is closed. Go starts
// every process while holding that lock for writing, so no process started
// meanwhile inherits the file open for writing, which would make Linux refuse
// to run it ("text file busy", go.dev/issue/22315). The new file also leaves
// behind a write of an old one that such a process may still hold.
func WriteProgram(name string, data []byte, perm fs.FileMode) error {
	if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	file, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return errors.Join(err, file.Close())
}
