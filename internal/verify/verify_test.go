package verify

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/nix"
	"github.com/spacelions/zhongkui/internal/testutil"
)

func TestPartsAndPickSize(t *testing.T) {
	want := []string{"build", "lint", "test", "security", "size"}
	if got := Parts(); !slices.Equal(got, want) {
		t.Errorf("Parts() = %q, want %q", got, want)
	}
	cmds := config.Commands{
		Build:    "go build ./...",
		Lint:     "golangci-lint run ./...",
		Test:     "go test ./...",
		Security: []string{"gitleaks"},
	}
	got := pick(cmds, "size")
	if got.Build != "" || got.Lint != "" || got.Test != "" ||
		len(got.Security) != 0 {
		t.Errorf("pick(cmds, size) = %+v, want empty commands", got)
	}
}

func TestRunSizePartAndCombined(t *testing.T) {
	dir := initRepo(t, `
[protected]
documents = ["AGENTS.md"]

[commands]
build = "echo should not run"

[size]
max_added_lines = 5
exclude = ["**/*_test.go"]
`)
	// A missing nix binary guarantees --only size never invokes nix.
	t.Setenv("PATH", filepath.Join(t.TempDir(), "empty")+
		string(os.PathListSeparator)+dirOfProgram(t, "git"))
	flow := New(git.Repo{Dir: dir}, nix.Shell{})

	// Under limit passes without calling nix.
	runGit(t, dir, "checkout", "-q", "-b", "small")
	writeFile(t, dir, "a.go", "1\n2\n3\n4\n5\n")
	writeFile(t, dir, "a_test.go", strings.Repeat("x\n", 50))
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "small change")
	out, err := flow.Run(t.Context(), "main", "main", "size")
	if err != nil || out != "" {
		t.Fatalf("Run(main, size) small = %q, %v; want empty pass", out, err)
	}

	// Over limit fails with size report alone even when AGENTS.md changed.
	runGit(t, dir, "checkout", "-q", "-b", "large", "main")
	writeFile(t, dir, "AGENTS.md", "changed\n")
	writeFile(t, dir, "b.go", "1\n2\n3\n4\n5\n6\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "large change")
	out, err = flow.Run(t.Context(), "main", "main", "size")
	want := "product code too large: 7 added lines (limit 5)\n" +
		"  b.go: +6\n" +
		"  AGENTS.md: +1\n" +
		"split this change into smaller pull requests.\n"
	if err != nil || out != want {
		t.Fatalf("Run(main, size) large =\n%q, %v\nwant:\n%q", out, err, want)
	}

	// Orphan branch returns git diff-tree error.
	runGit(t, dir, "checkout", "-q", "--orphan", "lonely")
	runGit(t, dir, "commit", "-q", "--allow-empty", "-m", "lonely")
	if _, err := flow.Run(t.Context(), "main", "main", "size"); err == nil ||
		!strings.Contains(err.Error(), "no merge base found") {
		t.Fatalf("Run(main, size) orphan = %v, want no merge base found", err)
	}

	// Omitted [size] passes with --only size.
	noSizeDir := initRepo(t, "[commands]\nbuild = \"echo nope\"\n")
	noSizeFlow := New(git.Repo{Dir: noSizeDir}, nix.Shell{})
	out, err = noSizeFlow.Run(t.Context(), "main", "main", "size")
	if err != nil || out != "" {
		t.Fatalf("Run without [size] = %q, %v; want empty pass", out, err)
	}
}

func TestRunSizeBase(t *testing.T) {
	dir := initRepo(t, "[commands]\nbuild = \"echo never\"\n\n"+
		"[size]\nmax_added_lines = 5\n")
	// With no nix, a build that starts would fail with another error.
	t.Setenv("PATH", filepath.Join(t.TempDir(), "empty")+
		string(os.PathListSeparator)+dirOfProgram(t, "git"))
	flow := New(git.Repo{Dir: dir}, nix.Shell{})
	runGit(t, dir, "checkout", "-q", "-b", "lower")
	writeFile(t, dir, "low.go", "1\n2\n3\n4\n5\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "lower layer")
	runGit(t, dir, "checkout", "-q", "-b", "upper")
	writeFile(t, dir, "up.go", "1\n2\n3\n4\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "upper layer")

	// From main both layers count; from lower, only the upper one.
	out, err := flow.Run(t.Context(), "main", "main", "size")
	want := "product code too large: 9 added lines (limit 5)\n"
	if err != nil || !strings.HasPrefix(out, want) {
		t.Fatalf("Run from main = %q, %v; want prefix %q", out, err, want)
	}
	out, err = flow.Run(t.Context(), "main", "lower", "size")
	if err != nil || out != "" {
		t.Fatalf("Run from lower = %q, %v; want empty pass", out, err)
	}

	// An unknown or empty size base stops the run, whatever the part,
	// before any check.
	for _, part := range append(Parts(), "") {
		for _, name := range []string{"nosuch", ""} {
			out, err = flow.Run(t.Context(), "main", name, part)
			want := fmt.Sprintf("size base %q not found", name)
			if err == nil || err.Error() != want || out != "" {
				t.Errorf("Run(main, %q, %q) = %q, %v; want error %q",
					name, part, out, err, want)
			}
		}
	}

	// git's own error comes through.
	runGit(t, dir, "update-ref", "refs/remotes/origin/tree", "main^{tree}")
	_, err = flow.Run(t.Context(), "main", "origin/tree", "size")
	if err == nil || !strings.HasPrefix(err.Error(), "git rev-parse: ") {
		t.Errorf("Run from a branch that is a tree = %v", err)
	}
}

// A size base that is the base branch is the very commit the settings came
// from, however the branch moves during the run.
func TestRunSizeCountsFromTheBaseCommitItFound(t *testing.T) {
	dir := initRepo(t, "[size]\nmax_added_lines = 5\n")
	runGit(t, dir, "checkout", "-q", "-b", "topic")
	writeFile(t, dir, "a.go", "1\n2\n3\n4\n5\n6\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "topic")
	// A git that moves main to topic once it has read main's commit, so
	// that looking main up again would find nothing added.
	realGit := filepath.Join(dirOfProgram(t, "git"), "git")
	testutil.FakeProgram(t, "git", "#!/bin/sh\n"+
		"'"+realGit+"' \"$@\" || exit\n"+
		"case \"$*\" in *'refs/heads/main^{commit}')\n"+
		"	exec '"+realGit+"' update-ref refs/heads/main topic ;;\n"+
		"esac\n")

	out, err := New(git.Repo{Dir: dir}, nix.Shell{}).
		Run(t.Context(), "main", "main", "size")
	want := "product code too large: 6 added lines (limit 5)\n"
	if err != nil || !strings.HasPrefix(out, want) {
		t.Fatalf("Run = %q, %v; want prefix %q", out, err, want)
	}
	// main did move.
	runGit(t, dir, "merge-base", "--is-ancestor", "topic", "main")
}

func initRepo(t *testing.T, settings string) string {
	t.Helper()
	testutil.ClearRepoEnv(t)
	dir := t.TempDir()
	for name, value := range map[string]string{
		"GIT_AUTHOR_NAME":         "zk test",
		"GIT_AUTHOR_EMAIL":        "zk@example.invalid",
		"GIT_COMMITTER_NAME":      "zk test",
		"GIT_COMMITTER_EMAIL":     "zk@example.invalid",
		"GIT_CONFIG_GLOBAL":       os.DevNull,
		"GIT_CONFIG_NOSYSTEM":     "1",
		"GIT_CEILING_DIRECTORIES": filepath.Dir(dir),
	} {
		t.Setenv(name, value)
	}
	writeFile(t, dir, ".zhongkui/config.toml", settings)
	writeFile(t, dir, "AGENTS.md", "rules\n")
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "init")
	return dir
}

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func dirOfProgram(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(path)
}

func TestIsPartAndPickNewNames(t *testing.T) {
	for _, name := range append(Parts(), "pull-request-lines", "folder-files") {
		if !IsPart(name) {
			t.Errorf("IsPart(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"", "nosuch", "folder", "lines", "Size"} {
		if IsPart(name) {
			t.Errorf("IsPart(%q) = true, want false", name)
		}
	}
	cmds := config.Commands{
		Build:    "go build ./...",
		Lint:     "golangci-lint run ./...",
		Test:     "go test ./...",
		Security: []string{"gitleaks"},
	}
	for _, name := range []string{"pull-request-lines", "folder-files"} {
		got := pick(cmds, name)
		if got.Build != "" || got.Lint != "" || got.Test != "" ||
			len(got.Security) != 0 {
			t.Errorf("pick(cmds, %s) = %+v, want empty commands", name, got)
		}
	}
}

func TestRunBothLimits(t *testing.T) {
	dir := initRepo(t, `
[commands]
build = "echo should not run"

[pull_request]
max_added_lines = 3

[folder]
max_product_files = 1

[product_code]
exclude = ["**/*_test.go"]
`)
	// With no nix, a build that starts would fail with another error.
	t.Setenv("PATH", filepath.Join(t.TempDir(), "empty")+
		string(os.PathListSeparator)+dirOfProgram(t, "git"))
	flow := New(git.Repo{Dir: dir}, nix.Shell{})
	runGit(t, dir, "checkout", "-q", "-b", "topic")
	writeFile(t, dir, "pkg/a.go", "1\n2\n")
	writeFile(t, dir, "pkg/b.go", "1\n2\n")
	writeFile(t, dir, "pkg/c_test.go", "1\n2\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "over both limits")

	lines := "product code too large: 4 added lines (limit 3)\n" +
		"  pkg/a.go: +2\n" +
		"  pkg/b.go: +2\n" +
		"split this change into smaller pull requests.\n"
	folders := "folders over the product file limit (limit 1):\n" +
		"  pkg: 2 files\n" +
		"split each folder by what its parts belong to.\n"
	for part, want := range map[string]string{
		"pull-request-lines": lines,
		"size":               lines,
		"folder-files":       folders,
	} {
		out, err := flow.Run(t.Context(), "main", "main", part)
		if err != nil || out != want {
			t.Errorf("Run(%s) =\n%q, %v\nwant:\n%q", part, out, err, want)
		}
	}
	// A command part runs neither limit.
	if out, err := flow.Run(t.Context(), "main", "main", "lint"); err != nil ||
		out != "" {
		t.Errorf("Run(lint) = %q, %v; want empty pass", out, err)
	}
	// The count of files needs no commit in common with the base branch.
	runGit(t, dir, "checkout", "-q", "--orphan", "lonely")
	runGit(t, dir, "commit", "-q", "-m", "lonely")
	out, err := flow.Run(t.Context(), "main", "main", "folder-files")
	if err != nil || out != folders {
		t.Errorf("Run(folder-files) orphan = %q, %v; want %q",
			out, err, folders)
	}
}

// A run of every check reports the limits after the protected files and
// before the commands, and git's failure to list the files stops it.
func TestRunEveryCheckWithBothLimits(t *testing.T) {
	dir := initRepo(t, "[protected]\ndocuments = [\"AGENTS.md\"]\n"+
		"[pull_request]\nmax_added_lines = 1\n"+
		"[folder]\nmax_product_files = 1\n")
	runGit(t, dir, "checkout", "-q", "-b", "topic")
	writeFile(t, dir, "AGENTS.md", "changed\n")
	writeFile(t, dir, "a.go", "1\n")
	writeFile(t, dir, "b.go", "1\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "topic")
	flow := New(git.Repo{Dir: dir}, nix.Shell{})

	out, err := flow.Run(t.Context(), "main", "main", "")
	want := "protected files changed:\n" +
		"  AGENTS.md\n" +
		"\n" +
		"product code too large: 3 added lines (limit 1)\n" +
		"  AGENTS.md: +1\n" +
		"  a.go: +1\n" +
		"  b.go: +1\n" +
		"split this change into smaller pull requests.\n" +
		"\n" +
		"folders over the product file limit (limit 1):\n" +
		"  .: 2 files\n" +
		"split each folder by what its parts belong to.\n"
	if err != nil || out != want {
		t.Fatalf("Run =\n%q, %v\nwant:\n%q", out, err, want)
	}

	realGit := filepath.Join(dirOfProgram(t, "git"), "git")
	testutil.FakeProgram(t, "git", "#!/bin/sh\n"+
		"case $1 in hash-object) echo 'fatal: no tree' >&2; exit 128 ;; esac\n"+
		"exec '"+realGit+"' \"$@\"\n")
	for _, part := range []string{"", "folder-files"} {
		out, err = flow.Run(t.Context(), "main", "main", part)
		if err == nil || err.Error() != "git hash-object: no tree" ||
			out != "" {
			t.Errorf("Run(%q) = %q, %v; want git's error", part, out, err)
		}
	}
}
