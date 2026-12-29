package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/nix"
	"github.com/spacelions/zhongkui/internal/testutil"
	"github.com/spacelions/zhongkui/internal/verify"
)

// stack makes a repository where main limits added lines to one, lower adds
// two lines to main and upper, checked out, adds one line to lower.
func stack(t *testing.T) string {
	t.Helper()
	testutil.ClearRepoEnv(t)
	dir := t.TempDir()
	for name, value := range map[string]string{
		"GIT_AUTHOR_NAME":     "zk test",
		"GIT_AUTHOR_EMAIL":    "zk@example.invalid",
		"GIT_COMMITTER_NAME":  "zk test",
		"GIT_COMMITTER_EMAIL": "zk@example.invalid",
		"GIT_CONFIG_GLOBAL":   os.DevNull,
		"GIT_CONFIG_NOSYSTEM": "1",
		// Never find a repository above the temporary directory.
		"GIT_CEILING_DIRECTORIES": filepath.Dir(dir),
	} {
		t.Setenv(name, value)
	}
	commit := func(file, content string) {
		full := filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "add", ".")
		gitIn(t, dir, "commit", "-q", "-m", file)
	}
	gitIn(t, dir, "init", "-q", "-b", "main")
	commit(".zhongkui/config.toml", "[size]\nmax_added_lines = 1\n")
	gitIn(t, dir, "checkout", "-q", "-b", "lower")
	commit("lower.go", "1\n2\n")
	gitIn(t, dir, "checkout", "-q", "-b", "upper")
	commit("upper.go", "1\n")
	return dir
}

// gitIn runs git with args in dir, and fails the test if git fails.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// --size-base moves where the [size] count starts. When it is not given it is
// --base, and an empty value that was given is not found.
func TestVerifySizeBaseFlag(t *testing.T) {
	flow := verify.New(git.Repo{Dir: stack(t)}, nix.Shell{})
	const tooLarge = "product code too large: 3 added lines (limit 1)\n"
	for _, tt := range []struct {
		args            []string
		report, wantErr string
	}{
		{[]string{"--base", "main"}, tooLarge, "checks failed"},
		{[]string{"--base", "lower"}, "", ""},
		{[]string{"--base", "main", "--size-base", "lower"}, "", ""},
		{
			[]string{"--base", "main", "--size-base", ""},
			"", `size base "" not found`,
		},
	} {
		var out bytes.Buffer
		err := Execute(t.Context(), Options{
			Args:   append([]string{"verify", "--only", "size"}, tt.args...),
			Stdout: &out,
			Stderr: &out,
			Verify: flow,
		})
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != tt.wantErr || !strings.HasPrefix(out.String(), tt.report) ||
			(tt.report == "" && out.Len() > 0) {
			t.Errorf("verify %q = %q, %q; want %q, %q",
				tt.args, out.String(), got, tt.report, tt.wantErr)
		}
	}
}

func TestVerifyOnlyFlagListsSize(t *testing.T) {
	stdout, stderr, err := run(t, "verify", "--help")
	if err != nil || stderr != "" {
		t.Fatalf("verify --help = %q, %q, %v", stdout, stderr, err)
	}
	for _, want := range []string{
		"build, lint, test, security or size",
		"product code size check",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("verify --help missing %q:\n%s", want, stdout)
		}
	}

	_, _, err = run(t, "verify", "--only", "unknown")
	wantErr := "must be build, lint, test, security or size"
	if err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Errorf("verify --only unknown = %v, want %q", err, wantErr)
	}
}

// The new names give what the old ones give, though the help's line for
// --only and the message for an unknown part still list the old ones.
func TestVerifyNewNames(t *testing.T) {
	flow := verify.New(git.Repo{Dir: stack(t)}, nix.Shell{})
	const tooLarge = "product code too large: 3 added lines (limit 1)\n"
	const together = "if any flags in the group [lines-base size-base] are " +
		"set none of the others can be; [lines-base size-base] were all set"
	for _, tt := range []struct {
		args            []string
		report, wantErr string
	}{
		{
			[]string{"--only", "pull-request-lines", "--base", "main"},
			tooLarge, "checks failed",
		},
		{
			[]string{
				"--only", "pull-request-lines", "--base", "main",
				"--lines-base", "lower",
			},
			"", "",
		},
		{
			[]string{"--only", "size", "--base", "main", "--lines-base", "lower"},
			"", "",
		},
		{[]string{"--only", "folder-files", "--base", "main"}, "", ""},
		{
			[]string{"--base", "main", "--lines-base", ""},
			"", `size base "" not found`,
		},
		{
			[]string{"--base", "main", "--lines-base", "nosuch"},
			"", `size base "nosuch" not found`,
		},
		{
			[]string{
				"--base", "main", "--lines-base", "lower",
				"--size-base", "lower",
			},
			"", together,
		},
	} {
		var out bytes.Buffer
		err := Execute(t.Context(), Options{
			Args:   append([]string{"verify"}, tt.args...),
			Stdout: &out,
			Stderr: &out,
			Verify: flow,
		})
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != tt.wantErr || !strings.HasPrefix(out.String(), tt.report) ||
			(tt.report == "" && out.Len() > 0) {
			t.Errorf("verify %q = %q, %q; want %q, %q",
				tt.args, out.String(), got, tt.report, tt.wantErr)
		}
	}
}

func TestVerifyHelpSaysTheNewNames(t *testing.T) {
	stdout, stderr, err := run(t, "verify", "--help")
	if err != nil || stderr != "" {
		t.Fatalf("verify --help = %q, %q, %v", stdout, stderr, err)
	}
	for _, want := range []string{
		"--lines-base string",
		"pull-request-lines",
		"folder-files",
		"[folder] limit",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("verify --help missing %q:\n%s", want, stdout)
		}
	}
}
