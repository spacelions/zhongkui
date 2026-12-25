package e2e_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// SPA-259 AC1: make build puts zk into bin/, and its zk --version names the
// commit it was built from. It builds in a clone, so that it never replaces
// the zk in this checkout's bin/.
func TestMakeBuild(t *testing.T) {
	testutil.ClearRepoEnv(t)
	// Only other programs read the Makefile. Reading it here makes go test run
	// this again when it changes, instead of using a cached result.
	if _, err := os.ReadFile("../Makefile"); err != nil {
		t.Fatal(err)
	}
	clone := filepath.Join(t.TempDir(), "clone")
	output(t, ".", "git", "clone", "-q", "..", clone)
	output(t, clone, "make", "build")

	commit := strings.Fields(output(t, clone,
		"git", "log", "-1", "--no-show-signature", "--format=%H %ct"))
	seconds, err := strconv.ParseInt(commit[1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	// Go's version for a commit of a module that has no version tag.
	want := "zk version v0.0.0-" +
		time.Unix(seconds, 0).UTC().Format("20060102150405") + "-" +
		commit[0][:12] + "\n"
	got := output(t, clone, filepath.Join(clone, "bin", "zk"), "--version")
	if got != want {
		t.Errorf("zk --version = %q, want %q", got, want)
	}
}

// output runs a program in dir and returns what it printed to stdout.
func output(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Dir = dir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, stderr.String())
	}
	return string(out)
}
