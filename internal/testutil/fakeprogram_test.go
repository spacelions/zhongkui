package testutil_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// TestWriteProgramReplaces checks that WriteProgram puts a new file in place
// of one that a process still holds open for writing, as a process that
// another test starts may, and that the new file runs all the same. Holding
// the old file also keeps its inode from being given to the new one.
func TestWriteProgramReplaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prog")
	err := os.WriteFile(path, []byte("#!/bin/sh\nexit 1\n"), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	old, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = old.Close() }()
	before, err := old.Stat()
	if err != nil {
		t.Fatal(err)
	}
	err = testutil.WriteProgram(path, []byte("#!/bin/sh\necho ok\n"), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) {
		t.Error("WriteProgram wrote into the old file instead of a new one")
	}
	out, err := exec.CommandContext(t.Context(), path).Output()
	if err != nil || string(out) != "ok\n" {
		t.Errorf("running the program: %q, %v", out, err)
	}
}
