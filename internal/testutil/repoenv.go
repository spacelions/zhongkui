package testutil

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// ClearRepoEnv unsets, for the test, every variable that git calls local to a
// repository. A git hook, such as the pre-push hook that runs the tests,
// exports GIT_DIR and others, which would point the test's git commands at the
// repository being pushed instead of a temporary one. The hook, CI and zk
// verify also run the tests with GIT_DIR=/dev/null, so a test whose git
// commands keep it fails.
func ClearRepoEnv(t *testing.T) {
	t.Helper()
	names, err := repoEnvNames(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		t.Setenv(name, "") // restores the old value after the test
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
}

// WithoutRepoEnv returns the environment without the variables that
// ClearRepoEnv unsets, for one command's Env: where there is no test, as in
// TestMain, or where the test's own environment has to stay as it is.
func WithoutRepoEnv(ctx context.Context) ([]string, error) {
	names, err := repoEnvNames(ctx)
	return slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(names, name)
	}), err
}

// repoEnvNames lists the variables that git calls local to a repository.
func repoEnvNames(ctx context.Context) ([]string, error) {
	out, err := exec.CommandContext(ctx,
		"git", "rev-parse", "--local-env-vars").Output()
	if err != nil {
		return nil, fmt.Errorf("git rev-parse --local-env-vars: %w", err)
	}
	return strings.Fields(string(out)), nil
}
