package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// newRepo makes a repository with one commit on main, holding a/b.txt.
func newRepo(t *testing.T) Repo {
	t.Helper()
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
}
