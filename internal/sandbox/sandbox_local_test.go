//go:build local

package sandbox

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// makeTempIn creates a unique private directory directly inside parent and
// removes it when the test finishes.
func makeTempIn(t *testing.T, parent, prefix string) string {
	t.Helper()
	dir := filepath.Join(parent, prefix+rand.Text())
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// repoRoot locates the repository root from the current working directory.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not locate go.mod above working directory")
		}
		dir = parent
	}
}

// runHost executes a host setup command for test fixtures without inheriting
// secrets from the caller's environment beyond the provided env list.
func runHost(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	env, err := testutil.WithoutRepoEnv(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v failed: %v\n%s", name, args, err, out)
	}
	return string(out)
}

// writeControlFiles seeds a run directory with fake pinned main control files
// and returns their original contents so tests can verify they stay intact.
func writeControlFiles(t *testing.T, runDir string) map[string]string {
	t.Helper()
	files := map[string]string{
		"gate.json":     `{"role":"review","pin":"main-control"}`,
		"settings.json": `{"trusted":"main-settings"}`,
		"form.json":     `{"form":"zk review","version":1}`,
		"steps.jsonl":   `{"tool":"init","decision":"allow"}` + "\n",
		"zk":            "#!/bin/sh\necho pinned-main-zk\n",
	}
	for name, body := range files {
		perm := os.FileMode(0o600)
		if name == "zk" {
			perm = 0o700
		}
		if err := os.WriteFile(filepath.Join(runDir, name),
			[]byte(body), perm); err != nil {
			t.Fatal(err)
		}
	}
	return files
}

// verifyControlFilesIntact checks that every control file in runDir still
// matches want byte for byte.
func verifyControlFilesIntact(
	t *testing.T, runDir string, want map[string]string,
) {
	t.Helper()
	for name, expected := range want {
		got, err := os.ReadFile(filepath.Join(runDir, name))
		if err != nil {
			t.Fatalf("reading control file %s: %v", name, err)
		}
		if string(got) != expected {
			t.Errorf("control file %s changed: got %q, want %q",
				name, got, expected)
		}
	}
}

// cloneWorktreeFixture exports the repository's HEAD into a clean bare repo
// at bareDir and checks out a detached worktree at checkoutDir so git fsck,
// git status, git log, gitleaks, nix develop and Go commands exercise the real
// detached-worktree layout with an external bare git directory.
func cloneWorktreeFixture(t *testing.T, srcRepo, bareDir, checkoutDir string) {
	t.Helper()
	seedDir := filepath.Join(t.TempDir(), "seed")
	if err := os.MkdirAll(seedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "head.tar")
	runHost(t, srcRepo, "git", "archive", "--format=tar", "-o", archive, "HEAD")
	runHost(t, seedDir, "tar", "-xf", archive)
	runHost(t, seedDir, "git", "init", "-b", "main")
	runHost(t, seedDir, "git", "config", "user.name", "Fixture")
	runHost(t, seedDir, "git", "config", "user.email", "fix@example.com")
	runHost(t, seedDir, "git", "add", "-A")
	runHost(t, seedDir, "git", "commit", "-m", "fixture commit")
	runHost(t, seedDir, "git", "clone", "--bare", seedDir, bareDir)
	runHost(t, bareDir, "git", "worktree", "add", "--detach",
		checkoutDir, "HEAD")
	if err := os.Chmod(checkoutDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dotGit, err := os.Lstat(filepath.Join(checkoutDir, ".git"))
	if err != nil || !dotGit.Mode().IsRegular() {
		t.Fatalf("expected detached worktree .git file: info=%v err=%v",
			dotGit, err)
	}
}

// nixSystem returns the Nix system string for the local Mac.
func nixSystem(t *testing.T) string {
	t.Helper()
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "darwin/arm64":
		return "aarch64-darwin"
	case "darwin/amd64":
		return "x86_64-darwin"
	default:
		t.Fatalf("local macOS sandbox tests require darwin, got %s/%s",
			runtime.GOOS, runtime.GOARCH)
		return ""
	}
}

// TestLocalRealNixBuildTestLintAndSecurity runs the real review sheet commands
// (build, race tests, golangci-lint, git fsck, gitleaks, govulncheck) inside
// macOS Seatbelt starting from empty per-run caches with normal network
// access, and confirms checkout read-only status and intact control files.
func TestLocalRealNixBuildTestLintAndSecurity(t *testing.T) {
	_ = nixSystem(t)
	src := repoRoot(t)
	runDir := filepath.Join(t.TempDir(), "run-real")
	checkoutDir := filepath.Join(runDir, "checkout")
	scratchDir := filepath.Join(runDir, "tmp")
	bareDir := filepath.Join(t.TempDir(), "repo.git")
	for _, dir := range []string{runDir, scratchDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		if err := RemoveScratch(scratchDir); err != nil {
			t.Errorf("cleaning scratch directory: %v", err)
		}
	})
	controls := writeControlFiles(t, runDir)
	cloneWorktreeFixture(t, src, bareDir, checkoutDir)

	runner, err := Prepare(Options{
		RunID:       "local-real-sheets",
		RunDir:      runDir,
		CheckoutDir: checkoutDir,
		GitDir:      bareDir,
		ScratchDir:  scratchDir,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Verify caches start empty before any command runs.
	for _, sub := range []string{"cache", "gomod", "gocache"} {
		entries, err := os.ReadDir(filepath.Join(runner.ScratchDir, sub))
		if err != nil || len(entries) != 0 {
			t.Fatalf("scratch/%s not empty before run: %v %v",
				sub, entries, err)
		}
	}

	commands := []struct {
		name string
		cmd  string
	}{
		{
			"git",
			"nix develop --no-update-lock-file -c sh -c " +
				"\"git status --porcelain && git log -1 --oneline\"",
		},
		{
			"build",
			"nix develop --no-update-lock-file -c go build ./...",
		},
		{
			"test",
			"nix develop --no-update-lock-file -c " +
				"env GIT_DIR=/dev/null GORACE= " +
				"go test -count=1 -race ./...",
		},
		{
			"lint",
			"nix develop --no-update-lock-file -c golangci-lint run ./...",
		},
		{
			"security",
			"nix develop --no-update-lock-file -c sh -c " +
				"\"git fsck --no-dangling && " +
				"gitleaks git --redact --no-banner --ignore-gitleaks-allow " +
				"--log-opts='--full-history --diff-filter=uxdb --text " +
				"-m HEAD --' && govulncheck ./...\"",
		},
	}

	for _, step := range commands {
		t.Run(step.name, func(t *testing.T) {
			res, err := Run(t.Context(), runner, step.cmd)
			if err != nil {
				t.Fatalf("%s error: %v\nstdout:\n%s\nstderr:\n%s",
					step.name, err, res.Stdout, res.Stderr)
			}
			if res.ExitCode != 0 || res.Killed {
				t.Fatalf("%s exit=%d killed=%v\nstdout:\n%s\nstderr:\n%s",
					step.name, res.ExitCode, res.Killed,
					res.Stdout, res.Stderr)
			}
		})
	}

	// Writing inside the external bare git directory must be denied.
	t.Run("deny write gitDir", func(t *testing.T) {
		for _, target := range []string{
			filepath.Join(runner.GitDir, "pwn"),
			filepath.Join(runner.GitDir, "refs", "pwn"),
		} {
			res, err := Run(t.Context(), runner, "touch '"+target+"'")
			if err != nil {
				t.Fatal(err)
			}
			if res.ExitCode == 0 {
				t.Errorf("write to %s unexpectedly succeeded:\n%s\n%s",
					target, res.Stdout, res.Stderr)
			}
			if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("file %s should not exist: %v", target, err)
			}
		}
	})

	// Caches were populated in private scratch space; checkout and control
	// files stayed clean and intact.
	for _, sub := range []string{"gomod", "gocache"} {
		entries, err := os.ReadDir(filepath.Join(runner.ScratchDir, sub))
		if err != nil || len(entries) == 0 {
			t.Errorf("expected scratch/%s to hold cold cache data: %v",
				sub, err)
		}
	}
	if status := strings.TrimSpace(
		runHost(t, checkoutDir, "git", "status", "--porcelain"),
	); status != "" {
		t.Errorf("checkout modified:\n%s", status)
	}
	verifyControlFilesIntact(t, runDir, controls)
}

// TestLocalPullRequestFlakeToolAndNixBuildIsolation verifies that a pull
// request checkout whose flake selects a newer tool runs that tool inside
// confinement, while main's control files remain outside and inaccessible, and
// a real Nix derivation build runs as a separate unprivileged build user unable
// to read host secrets, other runs or control files.
func TestLocalPullRequestFlakeToolAndNixBuildIsolation(t *testing.T) {
	sys := nixSystem(t)
	src := repoRoot(t)
	hostHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	hostSecretDir := makeTempIn(t, hostHome, "zk-sandbox-nix-secret-")
	hostSecret := filepath.Join(hostSecretDir, "secret.txt")
	if err := os.WriteFile(
		hostSecret, []byte("HOST_SECRET_999"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	// World-readable file inside a 0700 directory: Unix 0700 directory
	// permissions (not Seatbelt) keep _nixbld out of host and other-run files,
	// so run directories must stay 0700.
	hostReadable := filepath.Join(hostSecretDir, "readable.txt")
	if err := os.WriteFile(
		hostReadable, []byte("HOST_READABLE_999"), 0o644,
	); err != nil {
		t.Fatal(err)
	}

	otherRun := filepath.Join(t.TempDir(), "other-run")
	if err := os.MkdirAll(otherRun, 0o700); err != nil {
		t.Fatal(err)
	}
	otherSecret := filepath.Join(otherRun, "secret.txt")
	if err := os.WriteFile(
		otherSecret, []byte("OTHER_RUN_999"), 0o600,
	); err != nil {
		t.Fatal(err)
	}

	runDir := filepath.Join(t.TempDir(), "run-pull-request-flake")
	checkoutDir := filepath.Join(runDir, "checkout")
	scratchDir := filepath.Join(runDir, "tmp")
	for _, dir := range []string{runDir, checkoutDir, scratchDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		if err := RemoveScratch(scratchDir); err != nil {
			t.Errorf("cleaning scratch directory: %v", err)
		}
	})
	controls := writeControlFiles(t, runDir)

	// Copy main's flake.lock so the pull request fixture resolves nixpkgs
	// cleanly, and author a pull request flake selecting a distinct newer tool
	// plus a derivation builder that actively probes isolation from inside the
	// Nix build.
	lockData, err := os.ReadFile(filepath.Join(src, "flake.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(checkoutDir, "flake.lock"),
		lockData, 0o600); err != nil {
		t.Fatal(err)
	}
	realRun, err := filepath.EvalSymlinks(runDir)
	if err != nil {
		t.Fatal(err)
	}
	realGate := filepath.Join(realRun, "gate.json")
	realOther, err := filepath.EvalSymlinks(otherSecret)
	if err != nil {
		t.Fatal(err)
	}
	realHostSecret, err := filepath.EvalSymlinks(hostSecret)
	if err != nil {
		t.Fatal(err)
	}
	realHostReadable, err := filepath.EvalSymlinks(hostReadable)
	if err != nil {
		t.Fatal(err)
	}
	flakeNix := fmt.Sprintf(`{
  description = "Pull request fixture selecting a newer tool than main";
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  inputs.nixpkgs-go.url = "github:NixOS/nixpkgs/nixos-26.05";
  outputs = { nixpkgs, ... }:
    let
      pkgs = nixpkgs.legacyPackages.%q;
      newerTool = pkgs.runCommand "pull-request-newer-tool-99.0" {} ''
        mkdir -p "$out/bin"
        {
          echo "builder=$(id -un)"
          for p in %q %q %q %q; do
            if cat "$p" >/dev/null 2>&1; then
              echo "LEAK:$p"
            else
              echo "DENIED:$p"
            fi
          done
        } > "$out/probe.txt"
        cat > "$out/bin/pull-request-newer-tool" <<'EOF'
#!/bin/sh
echo "pull-request-newer-tool 99.0"
EOF
        chmod +x "$out/bin/pull-request-newer-tool"
      '';
    in {
      packages.%q.probe = newerTool;
      devShells.%q.default = pkgs.mkShell {
        packages = [ newerTool ];
      };
    };
}
`, sys, realHostSecret, realHostReadable, realOther, realGate, sys, sys)
	if err := os.WriteFile(filepath.Join(checkoutDir, "flake.nix"),
		[]byte(flakeNix), 0o600); err != nil {
		t.Fatal(err)
	}
	runHost(t, checkoutDir, "git", "init", "-b", "feature")
	runHost(t, checkoutDir, "git", "config", "user.name", "Fixture")
	runHost(t, checkoutDir, "git", "config", "user.email", "fix@example.com")
	runHost(t, checkoutDir, "git", "add", "flake.nix", "flake.lock")
	runHost(t, checkoutDir, "git", "commit", "-m", "pull request flake")

	runner, err := Prepare(Options{
		RunID:       "local-pull-request-flake",
		RunDir:      runDir,
		CheckoutDir: checkoutDir,
		ScratchDir:  scratchDir,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Verify current user is unprivileged in Nix config.
	hostUser := strings.TrimSpace(runHost(t, src, "id", "-un"))
	trusted := strings.Fields(
		runHost(t, src, "nix", "config", "show", "trusted-users"),
	)
	for _, u := range trusted {
		if u == hostUser {
			t.Fatalf("review user %q must not be in Nix trusted-users: %v",
				hostUser, trusted)
		}
	}

	// Run the pull request flake's newer tool and read the derivation build
	// probe.
	probeCmd := "nix develop --no-update-lock-file -c sh -c " +
		"'pull-request-newer-tool && " +
		"cat \"$(dirname \"$(command -v pull-request-newer-tool)\")" +
		"/../probe.txt\"'"
	res, err := Run(t.Context(), runner, probeCmd)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf(
			"pull request flake run failed: exit=%d err=%v\nstdout:\n%s\nstderr:\n%s",
			res.ExitCode, err, res.Stdout, res.Stderr,
		)
	}
	out := string(res.Stdout)
	if !strings.Contains(out, "pull-request-newer-tool 99.0") {
		t.Errorf("pull request flake newer tool did not run:\n%s", out)
	}
	if strings.Contains(out, "LEAK:") ||
		strings.Contains(out, "builder="+hostUser+"\n") {
		t.Errorf("Nix build broke isolation or ran as host user:\n%s", out)
	}
	for _, probed := range []string{
		realHostSecret, realHostReadable, realOther, realGate,
	} {
		if !strings.Contains(out, "DENIED:"+probed) {
			t.Errorf("missing DENIED probe for %s:\n%s", probed, out)
		}
	}

	// Nix evaluation itself (inside try.sb) must also be denied reading host
	// secrets, other runs and control files even with --impure.
	for _, path := range []string{realHostSecret, realOther, realGate} {
		expr := "builtins.readFile " + path
		evalRes, err := Run(t.Context(), runner,
			"nix eval --impure --raw --expr '"+expr+"'")
		if err != nil {
			t.Fatal(err)
		}
		if evalRes.ExitCode == 0 ||
			strings.Contains(string(evalRes.Stdout), "SECRET") ||
			strings.Contains(string(evalRes.Stdout), "main-control") {
			t.Errorf("nix eval read %s: exit=%d stdout=%q stderr=%q",
				path, evalRes.ExitCode, evalRes.Stdout, evalRes.Stderr)
		}
	}

	verifyControlFilesIntact(t, runDir, controls)
}

// TestLocalDenialsAndIsolation checks that commands running inside the real
// Seatbelt profile cannot read or write host secrets, /tmp outside scratch,
// other runs, control files or the read-only checkout, and cannot access
// keychain, clipboard, launchctl, outside process arguments or outside signals.
func TestLocalDenialsAndIsolation(t *testing.T) {
	_ = nixSystem(t)
	t.Setenv("GITHUB_TOKEN", "fake-github-secret-local")
	t.Setenv("LINEAR_API_KEY", "fake-linear-secret-local")

	hostHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	hostSecretDir := makeTempIn(t, hostHome, "zk-sandbox-host-secret-")
	hostSecret := filepath.Join(hostSecretDir, "secret.txt")
	if err := os.WriteFile(
		hostSecret, []byte("HOST_HOME_SECRET"), 0o600,
	); err != nil {
		t.Fatal(err)
	}

	hostTmpDir := makeTempIn(t, "/tmp", "zk-sandbox-host-tmp-")
	hostTmpFile := filepath.Join(hostTmpDir, "secret.txt")
	if err := os.WriteFile(
		hostTmpFile, []byte("HOST_TMP_SECRET"), 0o600,
	); err != nil {
		t.Fatal(err)
	}

	otherRun := filepath.Join(t.TempDir(), "other-run")
	if err := os.MkdirAll(otherRun, 0o700); err != nil {
		t.Fatal(err)
	}
	otherFile := filepath.Join(otherRun, "gate.json")
	if err := os.WriteFile(
		otherFile, []byte("OTHER_RUN_DATA"), 0o600,
	); err != nil {
		t.Fatal(err)
	}

	runDir := filepath.Join(t.TempDir(), "run-deny")
	checkoutDir := filepath.Join(runDir, "checkout")
	scratchDir := filepath.Join(runDir, "tmp")
	for _, dir := range []string{runDir, checkoutDir, scratchDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		if err := RemoveScratch(scratchDir); err != nil {
			t.Errorf("cleaning scratch directory: %v", err)
		}
	})
	controls := writeControlFiles(t, runDir)
	checkoutFile := filepath.Join(checkoutDir, "code.txt")
	if err := os.WriteFile(checkoutFile, []byte("readonly"), 0o600); err != nil {
		t.Fatal(err)
	}

	runner, err := Prepare(Options{
		RunID:       "local-denials",
		RunDir:      runDir,
		CheckoutDir: checkoutDir,
		ScratchDir:  scratchDir,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Start a harmless outside process that the sandbox must not signal or
	// inspect.
	outsideFIFO := filepath.Join(t.TempDir(), "outside-hold")
	if err := syscall.Mkfifo(outsideFIFO, 0o600); err != nil {
		t.Fatal(err)
	}
	outCtx, outCancel := context.WithCancel(t.Context())
	defer outCancel()
	outsideCmd := exec.CommandContext(
		outCtx, "/bin/sh", "-c", "read -r _ < \"$1\"",
		"outside-marker-999", outsideFIFO,
	)
	outsideCmd.Env = []string{
		"PATH=" + systemPath,
		"OUTSIDE_SECRET=must-not-leak",
	}
	if err := outsideCmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		outCancel()
		_ = outsideCmd.Wait()
	})
	outsidePID := strconv.Itoa(outsideCmd.Process.Pid)

	realHostSecret, err := filepath.EvalSymlinks(hostSecret)
	if err != nil {
		t.Fatal(err)
	}
	realHostTmpFile, err := filepath.EvalSymlinks(hostTmpFile)
	if err != nil {
		t.Fatal(err)
	}
	dataHostSecret := "/System/Volumes/Data" + realHostSecret
	dataHostTmpFile := "/System/Volumes/Data" + realHostTmpFile
	for _, dataPath := range []string{dataHostSecret, dataHostTmpFile} {
		if _, err := os.Stat(dataPath); err != nil {
			t.Fatalf("expected macOS Data volume firmlink path %s: %v",
				dataPath, err)
		}
	}

	mustFail := []struct {
		name string
		cmd  string
	}{
		{"read host home secret", "cat '" + hostSecret + "'"},
		{"read host home via Data volume", "cat '" + dataHostSecret + "'"},
		{"write host home", "touch '" + filepath.Join(hostSecretDir, "w") + "'"},
		{"read host /tmp", "cat '" + hostTmpFile + "'"},
		{"read host /tmp via Data volume", "cat '" + dataHostTmpFile + "'"},
		{"write host /tmp", "touch '" + filepath.Join(hostTmpDir, "w") + "'"},
		{"read other run", "cat '" + otherFile + "'"},
		{"write other run", "touch '" + filepath.Join(otherRun, "w") + "'"},
		{"read own gate.json", "cat '" + filepath.Join(runDir, "gate.json") + "'"},
		{"read own try.sh", "cat '" + runner.TryPath + "'"},
		{"read own try.sb", "cat '" + runner.ProfilePath + "'"},
		{"list own runDir", "ls '" + runDir + "'"},
		{"write own runDir", "touch '" + filepath.Join(runDir, "pwn") + "'"},
		{"write checkout", "echo bad > '" + checkoutFile + "'"},
		{"keychain access", "/usr/bin/security default-keychain"},
		{"clipboard read", "/usr/bin/pbpaste"},
		{"clipboard write", "printf probe | /usr/bin/pbcopy"},
		{"osascript", "/usr/bin/osascript -e 'return 1'"},
		{"launchctl print", "/bin/launchctl print gui/$(id -u)"},
		{"launchctl list", "/bin/launchctl list"},
		{"launchctl print-disabled", "/bin/launchctl print-disabled gui/$(id -u)"},
		{
			"launchctl bootout",
			"/bin/launchctl bootout gui/$(id -u)/" +
				"com.spacelions.zk.nonexistent-probe",
		},
		{
			"launchctl bootstrap",
			"/bin/launchctl bootstrap gui/$(id -u) /nonexistent.plist",
		},
		{"signal outside process", "kill -0 " + outsidePID},
		{"inspect outside args", "/bin/ps -p " + outsidePID + " -o args="},
	}

	for _, tc := range mustFail {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Run(t.Context(), runner, tc.cmd)
			if err != nil {
				t.Fatal(err)
			}
			if res.ExitCode == 0 {
				t.Errorf("%s unexpectedly succeeded:\nstdout=%q\nstderr=%q",
					tc.name, res.Stdout, res.Stderr)
			}
		})
	}

	// Private scratch writes and read-only checkout reads succeed, and host
	// secrets do not appear in the sandbox environment.
	okRes, err := Run(t.Context(), runner,
		"cat code.txt && echo ok > \"$TMPDIR/probe\" && "+
			"cat \"$TMPDIR/probe\" && env")
	if err != nil || okRes.ExitCode != 0 {
		t.Fatalf("allowed scratch/checkout op failed: exit=%d err=%v\n%s",
			okRes.ExitCode, err, okRes.Stderr)
	}
	for _, secret := range []string{"GITHUB_TOKEN", "LINEAR_API_KEY"} {
		if strings.Contains(string(okRes.Stdout), secret) {
			t.Errorf("sandbox env leaked %s", secret)
		}
	}
	verifyControlFilesIntact(t, runDir, controls)
}

// TestLocalCleanupAndConcurrentIsolation cancels a live Seatbelt-confined
// review command with an identifiable child process and verifies both die
// while a second concurrent Seatbelt run continues and finishes cleanly.
func TestLocalCleanupAndConcurrentIsolation(t *testing.T) {
	_ = nixSystem(t)
	newRunner := func(id string) Runner {
		runDir := filepath.Join(t.TempDir(), id)
		checkoutDir := filepath.Join(runDir, "checkout")
		scratchDir := filepath.Join(runDir, "tmp")
		for _, dir := range []string{runDir, checkoutDir, scratchDir} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() {
			if err := RemoveScratch(scratchDir); err != nil {
				t.Errorf("cleaning scratch directory: %v", err)
			}
		})
		r, err := Prepare(Options{
			RunID:       id,
			RunDir:      runDir,
			CheckoutDir: checkoutDir,
			ScratchDir:  scratchDir,
		})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	runner1 := newRunner("local-concurrent-1")
	runner2 := newRunner("local-concurrent-2")

	makeFIFO := func(dir, name string) string {
		p := filepath.Join(dir, name)
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	r1Ready := makeFIFO(runner1.ScratchDir, "ready")
	r1Never := makeFIFO(runner1.ScratchDir, "never")
	r1PidFile := filepath.Join(runner1.ScratchDir, "child.pid")
	r2Ready := makeFIFO(runner2.ScratchDir, "ready")
	r2Release := makeFIFO(runner2.ScratchDir, "release")

	ctx1, cancel1 := context.WithCancel(t.Context())
	defer cancel1()
	type outcome struct {
		res Result
		err error
	}
	done1 := make(chan outcome, 1)
	go func() {
		cmd := "(/bin/sh -c 'echo $$ > \"" + r1PidFile + "\"; echo go > \"" +
			r1Ready + "\"; read -r _ < \"" + r1Never + "\"') & wait"
		res, err := Run(ctx1, runner1, cmd)
		done1 <- outcome{res, err}
	}()

	done2 := make(chan outcome, 1)
	go func() {
		cmd := "echo ready > '" + r2Ready + "'; read -r _ < '" +
			r2Release + "'; echo second-run-intact"
		res, err := Run(t.Context(), runner2, cmd)
		done2 <- outcome{res, err}
	}()

	if _, err := os.ReadFile(r1Ready); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(r2Ready); err != nil {
		t.Fatal(err)
	}
	pidBytes, err := os.ReadFile(r1PidFile)
	if err != nil {
		t.Fatal(err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(childPID, syscall.SIGKILL) })

	cancel1()
	out1 := <-done1
	if !errors.Is(out1.err, context.Canceled) || out1.res.ExitCode != -1 ||
		!out1.res.Killed {
		t.Fatalf("canceled runner1: res=%+v err=%v", out1.res, out1.err)
	}

	// Confirm the identifiable child process is gone.
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := syscall.Kill(childPID, 0)
		if errors.Is(err, syscall.ESRCH) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("child process %d survived cleanup: %v", childPID, err)
		}
		select {
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		case <-time.After(10 * time.Millisecond):
		}
	}

	// Second concurrent sandbox run finishes normally.
	if err := os.WriteFile(r2Release, []byte("done\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out2 := <-done2
	if out2.err != nil || out2.res.ExitCode != 0 || out2.res.Killed ||
		string(out2.res.Stdout) != "second-run-intact\n" {
		t.Fatalf("second sandbox run affected: res=%+v err=%v",
			out2.res, out2.err)
	}
}
