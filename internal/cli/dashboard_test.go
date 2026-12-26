package cli

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/spacelions/zhongkui/internal/dashboard"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/keychain"
	"github.com/spacelions/zhongkui/internal/linear"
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
		Dashboard: dashboard.New(keychain.Keychain{}, linear.New(""),
			github.New(""), "lin_api_fake_unit", home),
	})
	want := "mkdir " + dir + "/home zk: forged[2J: not a directory"
	if err == nil || err.Error() != want {
		t.Errorf("zk dashboard: %q, want %q", err, want)
	}
}
