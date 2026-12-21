package git

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	writeFile(t, dir, "a/b.txt", "hello\n")
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "add", "a")
	runGit(t, dir, "commit", "-q", "-m", "first")
	return Repo{Dir: dir}
}

// runGit runs git with args in dir, and fails the test if git fails.
func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// writeFile writes content to the file name, a path below dir.
func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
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
	writeFile(t, repo.Dir, "a/b.txt", "changed\n")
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
	outside := Repo{Dir: t.TempDir()}
	_, _, err = outside.FileAt(t.Context(), "main", "a/b.txt")
	if err == nil || !strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("FileAt outside a repository: %v", err)
	}
	// A revision that starts with a dash is still a revision.
	runGit(t, repo.Dir, "update-ref", "refs/tags/-dash", "main")
	data, found, err = repo.FileAt(t.Context(), "-dash", "a/b.txt")
	if err != nil || !found || string(data) != "hello\n" {
		t.Errorf("FileAt(-dash) = %q, %v, %v; want the committed content",
			data, found, err)
	}
}

func TestChangedFiles(t *testing.T) {
	repo := newRepo(t)
	dir := repo.Dir
	for _, name := range []string{"d.txt", "e.txt", "f.txt", "same.txt"} {
		writeFile(t, dir, name, "hello\n")
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "more")
	// The current branch changes, adds, deletes and renames a file, and
	// turns one into a symbolic link.
	runGit(t, dir, "checkout", "-q", "-b", "topic")
	writeFile(t, dir, "a/b.txt", "changed\n")
	writeFile(t, dir, "new file.txt", "new\n")
	// Without -z, git would quote this name.
	writeFile(t, dir, "中文.txt", "new\n")
	runGit(t, dir, "rm", "-q", "d.txt")
	runGit(t, dir, "mv", "e.txt", "g.txt")
	runGit(t, dir, "rm", "-q", "f.txt")
	if err := os.Symlink("a/b.txt", filepath.Join(dir, "f.txt")); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "topic")
	// What main changes after the fork does not count, and neither does
	// the working tree, even with files named like the revisions.
	runGit(t, dir, "checkout", "-q", "main")
	writeFile(t, dir, "main.txt", "main\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "main")
	runGit(t, dir, "checkout", "-q", "topic")
	writeFile(t, dir, "same.txt", "uncommitted\n")
	for _, name := range []string{"untracked.txt", "main", "HEAD"} {
		writeFile(t, dir, name, "untracked\n")
	}

	want := []string{
		"a/b.txt", "d.txt", "e.txt", "f.txt", "g.txt", "new file.txt",
		"中文.txt",
	}
	got, err := repo.ChangedFiles(t.Context(), "main")
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("ChangedFiles(main) = %q, %v; want %q", got, err, want)
	}
	// Settings that change what git diff lists change nothing, from a
	// subdirectory either, and a revision may look like an option.
	runGit(t, dir, "config", "diff.relative", "true")
	runGit(t, dir, "config", "diff.renames", "true")
	sub := Repo{Dir: filepath.Join(dir, "a")}
	for _, tag := range []string{"-dash", "--"} {
		runGit(t, dir, "update-ref", "refs/tags/"+tag, "main")
		got, err = sub.ChangedFiles(t.Context(), tag)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("ChangedFiles(%s) in a/ = %q, %v; want %q",
				tag, got, err, want)
		}
	}
	got, err = repo.ChangedFiles(t.Context(), "topic")
	if err != nil || len(got) != 0 {
		t.Errorf("ChangedFiles(topic) = %q, %v; want nothing", got, err)
	}
	// Without a common commit there is no fork.
	runGit(t, dir, "checkout", "-q", "--orphan", "lonely")
	runGit(t, dir, "commit", "-q", "--allow-empty", "-m", "lonely")
	_, err = repo.ChangedFiles(t.Context(), "main")
	if err == nil || !strings.Contains(err.Error(), "no merge base found") {
		t.Errorf("ChangedFiles without a merge base: %v", err)
	}
}

func TestRoot(t *testing.T) {
	repo := newRepo(t)
	// git resolves symbolic links, such as macOS's /var.
	want, err := filepath.EvalSymlinks(repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	sub := Repo{Dir: filepath.Join(repo.Dir, "a")}
	got, err := sub.Root(t.Context())
	if err != nil || got != want {
		t.Errorf("Root in a/ = %q, %v; want %q", got, err, want)
	}
	// The .git directory is in no working tree.
	inGit := Repo{Dir: filepath.Join(repo.Dir, ".git")}
	_, err = inGit.Root(t.Context())
	if err == nil || !strings.Contains(err.Error(), "must be run in a work tree") {
		t.Errorf("Root in .git: %v", err)
	}
}
