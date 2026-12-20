package git

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// newRepo makes a repository with one commit on main, holding a/b.txt.
func newRepo(t *testing.T) Repo {
	t.Helper()
	clearRepoEnv(t)
	dir := t.TempDir()
	for name, value := range map[string]string{
		"GIT_AUTHOR_NAME":     "zk test",
		"GIT_AUTHOR_EMAIL":    "zk@example.invalid",
		"GIT_COMMITTER_NAME":  "zk test",
		"GIT_COMMITTER_EMAIL": "zk@example.invalid",
		"GIT_CONFIG_GLOBAL":   os.DevNull,
		"GIT_CONFIG_NOSYSTEM": "1",
		// Never find a repository above the temporary directories.
		"GIT_CEILING_DIRECTORIES": filepath.Dir(dir),
	} {
		t.Setenv(name, value)
	}
	if err := os.MkdirAll(filepath.Join(dir, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "a", "b.txt")
	if err := os.WriteFile(file, []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"add", "a"},
		{"commit", "-q", "-m", "first"},
	} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return Repo{Dir: dir}
}

// clearRepoEnv unsets, for the test, every variable that git calls local
// to a repository. A git hook, such as the pre-push hook that runs these
// tests, exports GIT_DIR and others, which would point the commands below at
// the repository being pushed instead of the temporary one.
func clearRepoEnv(t *testing.T) {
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

func TestHasCommit(t *testing.T) {
	repo := newRepo(t)
	for rev, want := range map[string]bool{"main": true, "nosuch": false} {
		got, err := repo.HasCommit(t.Context(), rev)
		if err != nil || got != want {
			t.Errorf("HasCommit(%q) = %v, %v; want %v", rev, got, err, want)
		}
	}
	outside := Repo{Dir: t.TempDir()}
	_, err := outside.HasCommit(t.Context(), "main")
	if err == nil || !strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("HasCommit outside a repository: %v", err)
	}
	// When git cannot even start, the error keeps the cause.
	missing := Repo{Dir: filepath.Join(t.TempDir(), "missing")}
	if _, err := missing.HasCommit(t.Context(), "main"); !errors.Is(
		err, fs.ErrNotExist,
	) {
		t.Errorf("HasCommit in a missing directory: %v", err)
	}
}

func TestFileAt(t *testing.T) {
	repo := newRepo(t)
	// The working tree does not count, only the commit.
	file := filepath.Join(repo.Dir, "a", "b.txt")
	if err := os.WriteFile(file, []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, found, err := repo.FileAt(t.Context(), "main", "a/b.txt")
	if err != nil || !found || string(data) != "hello\n" {
		t.Errorf("FileAt(a/b.txt) = %q, %v, %v; want the committed content",
			data, found, err)
	}
	_, found, err = repo.FileAt(t.Context(), "main", "missing.txt")
	if err != nil || found {
		t.Errorf("FileAt(missing.txt) = %v, %v; want not found", found, err)
	}
	if _, _, err := repo.FileAt(t.Context(), "main", "a"); err == nil {
		t.Error("FileAt(a), a directory, succeeded; want an error")
	}
	// A revision that starts with a dash is still a revision.
	tag := exec.CommandContext(t.Context(),
		"git", "update-ref", "refs/tags/-dash", "main")
	tag.Dir = repo.Dir
	if out, err := tag.CombinedOutput(); err != nil {
		t.Fatalf("git update-ref: %v\n%s", err, out)
	}
	data, found, err = repo.FileAt(t.Context(), "-dash", "a/b.txt")
	if err != nil || !found || string(data) != "hello\n" {
		t.Errorf("FileAt(-dash) = %q, %v, %v; want the committed content",
			data, found, err)
	}
}
