package testutil

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// ClearRepoEnv unsets, for the test, every variable that git calls local to a
// repository. A git hook, such as the pre-push hook that runs the tests,
// exports GIT_DIR and others, which would point the test's git commands at the
// repository being pushed instead of a temporary one.
func ClearRepoEnv(t *testing.T) {
	t.Helper()
	out, err := exec.CommandContext(t.Context(),
		"git", "rev-parse", "--local-env-vars").Output()
	if err != nil {
		t.Fatalf("git rev-parse --local-env-vars: %v", err)
	}
	for name := range strings.FieldsSeq(string(out)) {
		t.Setenv(name, "") // restores the old value after the test
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
}
