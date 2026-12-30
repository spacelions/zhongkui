package cli

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/spacelions/zhongkui/internal/dashboard"
	"github.com/spacelions/zhongkui/internal/store"
)

// TestCleanedError checks that an error of zk dashboard is cleaned before it is
// handed back to be printed: a home folder that is a file, whose name has a
// line break and an escape character, can neither forge a line nor steer the
// terminal.
func TestCleanedError(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home\nzk: forged\x1b[2J")
	if err := os.WriteFile(home, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := Execute(t.Context(), Options{
		Args:   []string{"dashboard"},
		Stdout: io.Discard,
		Stderr: io.Discard,
		Dashboard: dashboard.New(dashboard.Options{
			TrackerService: "Linear", Home: home, Store: store.New(home),
		}),
	})
	want := "mkdir " + dir + "/home zk: forged[2J: not a directory"
	if err == nil || err.Error() != want {
		t.Errorf("zk dashboard: %q, want %q", err, want)
	}
}

// TestCleanedProjectErrorService checks that cleaned preserves and sanitizes
// ProjectError.Service alongside Reason and Projects.
func TestCleanedProjectErrorService(t *testing.T) {
	got := cleaned(&dashboard.ProjectError{
		Service:  "Lin\near\x1b[2J",
		Reason:   "bad\nreason\x1b[31m",
		Projects: []string{"one\ntwo\x1b[0m"},
	})
	want := "bad reason[31m; Lin ear[2J's projects are:\n  one two[0m"
	if got == nil || got.Error() != want {
		t.Errorf("cleaned ProjectError = %q, want %q", got, want)
	}
}
