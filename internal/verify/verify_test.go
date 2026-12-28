package verify

import (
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
	out, err := flow.Run(t.Context(), "main", "size")
	if err != nil || out != "" {
		t.Fatalf("Run(main, size) small = %q, %v; want empty pass", out, err)
	}

	// Over limit fails with size report alone even when AGENTS.md changed.
	runGit(t, dir, "checkout", "-q", "-b", "large", "main")
	writeFile(t, dir, "AGENTS.md", "changed\n")
	writeFile(t, dir, "b.go", "1\n2\n3\n4\n5\n6\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "large change")
	out, err = flow.Run(t.Context(), "main", "size")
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
	if _, err := flow.Run(t.Context(), "main", "size"); err == nil ||
		!strings.Contains(err.Error(), "no merge base found") {
		t.Fatalf("Run(main, size) orphan = %v, want no merge base found", err)
	}

	// Omitted [size] passes with --only size.
	noSizeDir := initRepo(t, "[commands]\nbuild = \"echo nope\"\n")
	noSizeFlow := New(git.Repo{Dir: noSizeDir}, nix.Shell{})
	out, err = noSizeFlow.Run(t.Context(), "main", "size")
	if err != nil || out != "" {
		t.Fatalf("Run without [size] = %q, %v; want empty pass", out, err)
	}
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
