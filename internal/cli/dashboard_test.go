package cli

import (
	"io"
	"net/http/httptest"
	"testing"

	"github.com/spacelions/zhongkui/internal/dashboard"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/keychain"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/testutil"
)

// TestCleanedError checks that an error of zk dashboard is cleaned before it is
// handed back to be printed: an ID that the database does not have, typed with
// a line break and an escape character, can neither forge a line nor steer the
// terminal.
func TestCleanedError(t *testing.T) {
	server := httptest.NewServer(testutil.NewFakeAPI(500, "{}"))
	t.Cleanup(server.Close)
	err := Execute(t.Context(), Options{
		Args:   []string{"dashboard", "SPA-9\nzk: forged\x1b[2J"},
		Stdout: io.Discard,
		Stderr: io.Discard,
		Dashboard: dashboard.New(keychain.Keychain{}, linear.New(server.URL),
			github.New(server.URL), "lin_api_fake_unit", t.TempDir()),
	})
	want := "zk's database has no issue SPA-9 zk: forged[2J"
	if err == nil || err.Error() != want {
		t.Errorf("zk dashboard: %q, want %q", err, want)
	}
}
