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

// revParse returns the full name of the object that rev names in dir.
func revParse(t *testing.T, dir, rev string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(),
		"git", "-C", dir, "rev-parse", "--verify", rev).Output()
	if err != nil {
		t.Fatalf("git rev-parse %s: %v", rev, err)
	}
	return strings.TrimSpace(string(out))
}

func TestCommit(t *testing.T) {
	repo := newRepo(t)
	want := revParse(t, repo.Dir, "main")
	// Any name for the commit gives its full SHA, even an abbreviated SHA,
	// an annotated tag or a tag that starts with a dash.
	runGit(t, repo.Dir, "tag", "-a", "-m", "annotated", "annotated", "main")
	runGit(t, repo.Dir, "update-ref", "refs/tags/-dash", "main")
	for _, rev := range []string{"main", want[:7], "annotated", "-dash"} {
		got, found, err := repo.Commit(t.Context(), rev)
		if err != nil || !found || got != want {
			t.Errorf("Commit(%q) = %q, %v, %v; want %q", rev, got, found, err,
				want)
		}
	}
	// A tree or a file is not a commit: not found, like a name of nothing.
	for _, rev := range []string{
		revParse(t, repo.Dir, "main^{tree}"),
		revParse(t, repo.Dir, "main:a/b.txt"),
		"nosuch",
	} {
		got, found, err := repo.Commit(t.Context(), rev)
		if err != nil || found || got != "" {
			t.Errorf("Commit(%q) = %q, %v, %v; want not found", rev, got,
				found, err)
		}
	}
	outside := Repo{Dir: t.TempDir()}
	_, _, err := outside.Commit(t.Context(), "main")
	if err == nil || !strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("Commit outside a repository: %v", err)
	}
}

func TestBaseBranch(t *testing.T) {
	repo := newRepo(t)
	dir := repo.Dir
	first := revParse(t, dir, "main")
	runGit(t, dir, "commit", "-q", "--allow-empty", "-m", "second")
	second := revParse(t, dir, "main")
	// Tags of the branches' names, even one named like a full ref name,
	// point at the first commit, and git would take each name for its tag.
	for _, tag := range []string{"main", "origin/main", "refs/heads/topic"} {
		runGit(t, dir, "tag", tag, first)
	}
	runGit(t, dir, "tag", "release", first)
	runGit(t, dir, "update-ref", "refs/remotes/origin/main", second)
	for _, tt := range []struct{ name, want string }{
		// The local branch, not the tag.
		{"main", second},
		// With no local branch, the remote-tracking branch, not the tag.
		{"origin/main", second},
	} {
		got, err := repo.BaseBranch(t.Context(), tt.name)
		if err != nil || got != (Branch{Name: tt.name, SHA: tt.want}) {
			t.Errorf("BaseBranch(%s) = %+v, %v; want SHA %s", tt.name, got,
				err, tt.want)
		}
	}
	// A local branch comes before the remote-tracking one of its name.
	runGit(t, dir, "update-ref", "refs/remotes/origin/main", first)
	runGit(t, dir, "branch", "origin/main", second)
	got, err := repo.BaseBranch(t.Context(), "origin/main")
	if err != nil || got != (Branch{Name: "origin/main", SHA: second}) {
		t.Errorf("BaseBranch(origin/main) with a local branch = %+v, %v; "+
			"want SHA %s", got, err, second)
	}
	// A name of no branch is not found, even when it names a commit or a
	// ref.
	for _, name := range []string{
		"release", "topic", "HEAD", second, second[:7], "../tags/release",
		"main^{commit}", "nosuch",
	} {
		got, err := repo.BaseBranch(t.Context(), name)
		want := "base branch " + name + " not found"
		if err == nil || err.Error() != want || got != (Branch{}) {
			t.Errorf("BaseBranch(%s) = %+v, %v; want error %q", name, got,
				err, want)
		}
	}
	// A remote-tracking ref that points to no commit: git says why.
	runGit(t, dir, "update-ref", "refs/remotes/origin/tree",
		revParse(t, dir, "main^{tree}"))
	_, err = repo.BaseBranch(t.Context(), "origin/tree")
	if err == nil || !strings.HasPrefix(err.Error(), "git rev-parse: ") {
		t.Errorf("BaseBranch(origin/tree), a tree: %v", err)
	}
	outside := Repo{Dir: t.TempDir()}
	_, err = outside.BaseBranch(t.Context(), "main")
	if err == nil || !strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("BaseBranch outside a repository: %v", err)
	}
}

func TestBaseFile(t *testing.T) {
	repo := newRepo(t)
	first := Branch{Name: "main", SHA: revParse(t, repo.Dir, "main")}
	// A later commit and the working tree do not count, only the commit
	// that the branch had when it was found.
	writeFile(t, repo.Dir, "a/b.txt", "changed\n")
	runGit(t, repo.Dir, "commit", "-q", "-am", "change a/b.txt")
	writeFile(t, repo.Dir, "a/b.txt", "uncommitted\n")
	data, err := repo.BaseFile(t.Context(), first, "a/b.txt")
	if err != nil || string(data) != "hello\n" {
		t.Errorf("BaseFile(main, a/b.txt) = %q, %v; want the committed content",
			data, err)
	}
	// The error names the branch, not its commit.
	data, err = repo.BaseFile(t.Context(), first, "missing.txt")
	if want := "no missing.txt on main"; err == nil || err.Error() != want ||
		data != nil {
		t.Errorf("BaseFile(main, missing.txt) = %q, %v; want error %q",
			data, err, want)
	}
	// git's own errors come through.
	_, err = repo.BaseFile(t.Context(), first, "a")
	if err == nil || !strings.HasPrefix(err.Error(), "git cat-file: ") {
		t.Errorf("BaseFile(main, a), a directory: %v", err)
	}
	outside := Repo{Dir: t.TempDir()}
	_, err = outside.BaseFile(t.Context(), first, "a/b.txt")
	if err == nil || !strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("BaseFile outside a repository: %v", err)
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
	got, err := repo.ChangedFiles(t.Context(), "main", "HEAD")
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("ChangedFiles(main, HEAD) = %q, %v; want %q", got, err, want)
	}
	// Settings that change what git diff lists change nothing, from a
	// subdirectory either, and a revision may look like an option.
	runGit(t, dir, "config", "diff.relative", "true")
	runGit(t, dir, "config", "diff.renames", "true")
	sub := Repo{Dir: filepath.Join(dir, "a")}
	for _, tag := range []string{"-dash", "--"} {
		runGit(t, dir, "update-ref", "refs/tags/"+tag, "main")
		got, err = sub.ChangedFiles(t.Context(), tag, "HEAD")
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("ChangedFiles(%s, HEAD) in a/ = %q, %v; want %q",
				tag, got, err, want)
		}
	}
	got, err = repo.ChangedFiles(t.Context(), "topic", "HEAD")
	if err != nil || len(got) != 0 {
		t.Errorf("ChangedFiles(topic, HEAD) = %q, %v; want nothing", got, err)
	}
	// The head commit need not be the current one: with main checked out,
	// topic's changes are the same, whatever names topic, even a tag that
	// starts with a dash, the tag --, which now names topic, or an
	// untracked file named like it.
	runGit(t, dir, "checkout", "-q", "main")
	writeFile(t, dir, "topic", "untracked\n")
	runGit(t, dir, "update-ref", "refs/tags/-topic", "topic")
	runGit(t, dir, "update-ref", "refs/tags/--", "topic")
	sha, _, err := repo.Commit(t.Context(), "topic")
	if err != nil {
		t.Fatal(err)
	}
	for _, head := range []string{"topic", sha, "-topic", "--"} {
		got, err = repo.ChangedFiles(t.Context(), "main", head)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("ChangedFiles(main, %s) = %q, %v; want %q",
				head, got, err, want)
		}
	}
	// Without a common commit there is no fork.
	runGit(t, dir, "checkout", "-q", "--orphan", "lonely")
	runGit(t, dir, "commit", "-q", "--allow-empty", "-m", "lonely")
	_, err = repo.ChangedFiles(t.Context(), "main", "HEAD")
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
