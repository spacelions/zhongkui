package github

import (
	"testing"
	"time"
)

// TestNew checks that a client gives up on a call after 30 seconds, so a
// stalled connection cannot hang zk. Waiting that long on a stalled fake
// would slow every run, so the test reads the client's setting instead.
func TestNew(t *testing.T) {
	if got := New("http://127.0.0.1").http.Timeout; got != 30*time.Second {
		t.Errorf("New gives up after %v, want 30s", got)
	}
}
