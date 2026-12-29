// Package testutil holds helpers that tests share: FakeProgram puts a fake
// program first on PATH, FakeNix and the scripts next to it stand in for
// nix and golangci-lint, FakeGh stands in for gh, FakeSecurity stands in for
// macOS's security, FakeLaunchctl stands in for launchctl, FakeAgy stands in
// for Antigravity's agy, FakeAPI stands in for an HTTP API, such as
// GitHub's, behind a local server, FakeGitHub stands in for GitHub's
// GraphQL API as zk's poll asks it, and BehindTheDoor lists what a front door
// lets out from behind it.
package testutil

import (
	"os"
	"path/filepath"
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
