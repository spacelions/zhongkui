package git

import (
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFilesListsOneCommit(t *testing.T) {
	repo := newRepo(t)
	dir := repo.Dir
	mkdirAll(t, filepath.Join(dir, "internal"))
	mkdirAll(t, filepath.Join(dir, "README.md"))
	special := "internal/with space \"quote\" and\ttab.go"
	for _, name := range []string{
		special, "internal/中文.go", "internal/a_test.go", "internal/B_TEST.go",
		"README.md/x.go", "notes.md", "top.go",
	} {
		writeFile(t, dir, name, "x\n")
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "files")

	// Neither an uncommitted file nor a staged one is in the commit.
	writeFile(t, dir, "untracked.go", "x\n")
	writeFile(t, dir, "staged.go", "x\n")
	runGit(t, dir, "add", "staged.go")
	runGit(t, dir, "rm", "-q", "--cached", "top.go")

	all := []string{
		"README.md/x.go", "a/b.txt", "internal/B_TEST.go",
		"internal/a_test.go", special, "internal/中文.go", "notes.md", "top.go",
	}
	got, err := repo.Files(t.Context(), "HEAD", nil)
	if err != nil || !slices.Equal(got, all) {
		t.Fatalf("Files =\n%q, %v\nwant:\n%q", got, err, all)
	}

	// Patterns match from the top, in their case, and *.md covers no
	// folder that only ends in .md.
	want := []string{
		"README.md/x.go", "a/b.txt", "internal/B_TEST.go", special,
		"internal/中文.go", "top.go",
	}
	exclude := []string{"**/*_test.go", "*.md"}
	got, err = repo.Files(t.Context(), "HEAD", exclude)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("Files with exclude =\n%q, %v\nwant:\n%q", got, err, want)
	}

	// Hostile config and subdirectory execution do not skew the paths.
	runGit(t, dir, "config", "diff.relative", "true")
	runGit(t, dir, "config", "core.quotePath", "true")
	sub := Repo{Dir: filepath.Join(dir, "internal")}
	got, err = sub.Files(t.Context(), "HEAD", exclude)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("Files from subdir =\n%q, %v\nwant:\n%q", got, err, want)
	}

	// The first commit still holds only its own file.
	got, err = repo.Files(t.Context(), "HEAD~1", nil)
	if err != nil || !slices.Equal(got, []string{"a/b.txt"}) {
		t.Errorf("Files(HEAD~1) = %q, %v; want a/b.txt", got, err)
	}
}

// CI checks a pull request out as a merge of it into main.
func TestFilesOfAMergeCommit(t *testing.T) {
	repo := newRepo(t)
	dir := repo.Dir
	runGit(t, dir, "checkout", "-q", "-b", "topic")
	writeFile(t, dir, "topic.go", "x\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "topic")
	runGit(t, dir, "checkout", "-q", "main")
	writeFile(t, dir, "main.go", "x\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "main")
	runGit(t, dir, "merge", "-q", "--no-ff", "-m", "merge", "topic")

	want := []string{"a/b.txt", "main.go", "topic.go"}
	got, err := repo.Files(t.Context(), "HEAD", nil)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Files of a merge = %q, %v; want %q", got, err, want)
	}
}

// A repository of SHA-256 objects has a tree of nothing of its own.
func TestFilesInASHA256Repository(t *testing.T) {
	repo := newRepo(t)
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main", "--object-format=sha256")
	repo.Dir = dir
	// A commit of no file lists none.
	runGit(t, dir, "commit", "-q", "--allow-empty", "-m", "empty")
	got, err := repo.Files(t.Context(), "HEAD", nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("Files of an empty commit = %q, %v; want none", got, err)
	}
	writeFile(t, dir, "a.go", "x\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "a")
	got, err = repo.Files(t.Context(), "HEAD", nil)
	if err != nil || !slices.Equal(got, []string{"a.go"}) {
		t.Errorf("Files = %q, %v; want a.go", got, err)
	}
}

func TestFilesErrors(t *testing.T) {
	repo := newRepo(t)
	got, err := repo.Files(t.Context(), "nosuch", nil)
	if err == nil || !strings.HasPrefix(err.Error(), "git diff-tree: ") ||
		got != nil {
		t.Errorf("Files(nosuch) = %q, %v; want a git diff-tree error", got, err)
	}
	// In a missing directory git cannot start, not even to name the tree of
	// nothing.
	missing := Repo{Dir: filepath.Join(t.TempDir(), "missing")}
	_, err = missing.Files(t.Context(), "HEAD", nil)
	if !errors.Is(err, fs.ErrNotExist) ||
		!strings.HasPrefix(err.Error(), "git hash-object: ") {
		t.Errorf("Files in a missing directory: %v", err)
	}
}
