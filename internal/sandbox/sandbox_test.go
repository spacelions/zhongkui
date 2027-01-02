package sandbox

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// fakeTools creates executable fake sandbox-exec and nix binaries in a fresh
// directory and returns their paths. The fake sandbox-exec strips "-f <file>"
// and executes the remaining command directly.
func fakeTools(t *testing.T) (sandboxExec, nixBin string) {
	t.Helper()
	dir := t.TempDir()
	sandboxExec = writeExec(t, dir, "sandbox-exec", "#!/bin/sh\n"+
		"if [ \"$#\" -lt 3 ] || [ \"$1\" != \"-f\" ]; then\n"+
		"  echo 'bad sandbox-exec args' >&2\n"+
		"  exit 99\n"+
		"fi\n"+
		"shift 2\n"+
		"exec \"$@\"\n")
	nixBin = writeExec(t, dir, "nix", "#!/bin/sh\necho fake-nix \"$@\"\n")
	return sandboxExec, nixBin
}

// writeExec writes an executable script named name inside dir.
func writeExec(t *testing.T, dir, name, script string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// makeRunLayout creates runDir with checkout and tmp subdirectories inside it.
func makeRunLayout(t *testing.T) (runDir, checkoutDir, scratchDir string) {
	t.Helper()
	runDir = filepath.Join(t.TempDir(), "run-1")
	checkoutDir = filepath.Join(runDir, "checkout")
	scratchDir = filepath.Join(runDir, "tmp")
	for _, dir := range []string{runDir, checkoutDir, scratchDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return runDir, checkoutDir, scratchDir
}

// waitDead waits until pid no longer exists in the kernel process table.
func waitDead(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("process %d still alive: %v", pid, err)
		}
		select {
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// TestPrepareAndRenderedFiles checks generated try.sb and try.sh contents,
// strict owner-only permissions, re-prepare tightening, spaces in paths,
// sibling vs nested layouts, and PATH-based tool lookup.
func TestPrepareAndRenderedFiles(t *testing.T) {
	runDir, checkoutDir, scratchDir := makeRunLayout(t)
	sandboxExec, nixBin := fakeTools(t)

	// Pre-create one scratch subdir and both runner files with looser modes
	// to verify Prepare tightens them to 0700 / 0600.
	preHome := filepath.Join(scratchDir, "home")
	if err := os.Mkdir(preHome, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{profileName, scriptName} {
		p := filepath.Join(runDir, name)
		if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	runner, err := Prepare(Options{
		RunID:       "run-42",
		RunDir:      runDir,
		CheckoutDir: checkoutDir,
		ScratchDir:  scratchDir,
		SandboxExec: sandboxExec,
		Nix:         nixBin,
	})
	if err != nil {
		t.Fatal(err)
	}
	realRun, err := filepath.EvalSymlinks(runDir)
	if err != nil {
		t.Fatal(err)
	}
	if runner.RunID != "run-42" ||
		runner.TryPath != filepath.Join(realRun, scriptName) ||
		runner.ProfilePath != filepath.Join(realRun, profileName) ||
		runner.GitDir != "" {
		t.Fatalf("unexpected runner: %+v", runner)
	}

	// Verify strict permissions on scratch subdirs and runner files.
	for _, sub := range scratchDirs {
		info, err := os.Lstat(filepath.Join(runner.ScratchDir, sub))
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Errorf("scratch/%s: info=%v err=%v", sub, info, err)
		}
	}
	if info, err := os.Lstat(runner.ProfilePath); err != nil ||
		info.Mode().Perm() != 0o600 {
		t.Errorf("try.sb mode: info=%v err=%v", info, err)
	}
	if info, err := os.Lstat(runner.TryPath); err != nil ||
		info.Mode().Perm() != 0o700 {
		t.Errorf("try.sh mode: info=%v err=%v", info, err)
	}

	// Verify Seatbelt profile contents.
	sbBytes, err := os.ReadFile(runner.ProfilePath)
	if err != nil {
		t.Fatal(err)
	}
	sb := string(sbBytes)
	for _, want := range []string{
		"(version 1)",
		"(deny default)",
		";; Review run: run-42",
		"(deny sysctl-read\n  (sysctl-name-prefix \"kern.proc\"))",
		"(allow signal\n  (target same-sandbox))",
		"(deny job-creation)",
		"(deny lsopen)",
		"(deny mach-priv-host-port)",
		"(deny process-exec file-read*\n  (literal \"/bin/launchctl\")",
		"(deny process-info*)",
		"(allow process-info*\n  (target same-sandbox))",
		"(deny process-info-listpids)",
		"(deny process-info-codesignature)",
		"(allow process-info-codesignature\n  (target same-sandbox))",
		"(deny iokit-get-properties)",
		"(deny syscall-mig\n  (kernel-mig-routine host_get_io_master))",
		"(deny file-read* file-write*\n  (subpath \"" + realRun + "\"))",
		"(allow file-read-metadata\n  (literal \"" + realRun + "\"))",
		"(allow file-read*\n  (subpath \"" + runner.CheckoutDir + "\"))",
		"(allow file-read* file-write*\n  (subpath \"" +
			runner.ScratchDir + "\"))",
		"(subpath \"/System/Library\")",
		"(subpath \"/System/Cryptexes\")",
		"(subpath \"/System/iOSSupport\")",
		"(subpath \"/usr/bin\")",
		"(subpath \"/usr/lib\")",
		"(subpath \"/usr/libexec\")",
		"(subpath \"/usr/sbin\")",
		"(subpath \"/usr/share\")",
		"(subpath \"/usr/include\")",
		"(literal \"/nix/var/nix/daemon-socket/socket\")",
		"(literal \"/private/var/run/nix-daemon.socket\")",
		"(literal \"/private/var/run/mDNSResponder\")",
	} {
		if !strings.Contains(sb, want) {
			t.Errorf("try.sb missing %q:\n%s", want, sb)
		}
	}
	for _, unwanted := range []string{
		"(subpath \"/System\")",
		"(subpath \"/usr\")",
		"(target self)",
		"(target children)",
		"bare git repository",
	} {
		if strings.Contains(sb, unwanted) {
			t.Errorf("try.sb unexpectedly contains %q:\n%s", unwanted, sb)
		}
	}

	// Sibling layout with spaces, optional read-only GitDir and PATH lookup.
	base := filepath.Join(t.TempDir(), "with spaces")
	sibRun := filepath.Join(base, "run dir")
	sibCheckout := filepath.Join(base, "checkout dir")
	sibScratch := filepath.Join(base, "scratch dir")
	sibGitParent := filepath.Join(t.TempDir(), "bare repos")
	sibGitDir := filepath.Join(sibGitParent, "zk.git")
	for _, dir := range []string{sibRun, sibCheckout, sibScratch, sibGitDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	testutil.FakeProgram(t, "sandbox-exec", "#!/bin/sh\nshift 2\nexec \"$@\"\n")
	testutil.FakeProgram(t, "nix", "#!/bin/sh\necho ok\n")
	sibRunner, err := Prepare(Options{
		RunID:       "run-sibling",
		RunDir:      sibRun,
		CheckoutDir: sibCheckout,
		GitDir:      sibGitDir,
		ScratchDir:  sibScratch,
	})
	if err != nil {
		t.Fatal(err)
	}
	realGitDir, err := filepath.EvalSymlinks(sibGitDir)
	if err != nil {
		t.Fatal(err)
	}
	if sibRunner.GitDir != realGitDir {
		t.Fatalf("runner.GitDir = %q, want %q", sibRunner.GitDir, realGitDir)
	}
	sibSBBytes, err := os.ReadFile(sibRunner.ProfilePath)
	if err != nil {
		t.Fatal(err)
	}
	sibSB := string(sibSBBytes)
	if strings.Contains(sibSB, "Restore metadata stat") {
		t.Errorf("sibling layout should not emit RunAncestors:\n%s", sibSB)
	}
	wantGitRule := "(allow file-read*\n  (subpath \"" + realGitDir + "\"))"
	if !strings.Contains(sibSB, wantGitRule) {
		t.Errorf("try.sb missing read-only GitDir rule %q:\n%s",
			wantGitRule, sibSB)
	}
	wantGitAncestor := "(literal \"" + filepath.Dir(realGitDir) + "\")"
	if !strings.Contains(sibSB, wantGitAncestor) {
		t.Errorf("try.sb missing GitDir ancestor %q:\n%s",
			wantGitAncestor, sibSB)
	}
	if strings.Contains(sibSB, "file-write*\n  (subpath \""+realGitDir) {
		t.Errorf("try.sb unexpectedly allows writes to GitDir:\n%s", sibSB)
	}
}

// TestPrepareValidation checks every input validation rule for run IDs,
// directory paths, symlink targets, directory overlaps and tool paths.
func TestPrepareValidation(t *testing.T) {
	runDir, checkoutDir, scratchDir := makeRunLayout(t)
	sandboxExec, nixBin := fakeTools(t)
	valid := func() Options {
		return Options{
			RunID:       "run-1",
			RunDir:      runDir,
			CheckoutDir: checkoutDir,
			ScratchDir:  scratchDir,
			SandboxExec: sandboxExec,
			Nix:         nixBin,
		}
	}

	// Helper fixtures for symlink, regular-file, unsafe-target and colon cases.
	tmp := t.TempDir()
	regularFile := filepath.Join(tmp, "file")
	if err := os.WriteFile(regularFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	dirLink := filepath.Join(tmp, "dir-link")
	if err := os.Symlink(checkoutDir, dirLink); err != nil {
		t.Fatal(err)
	}
	unsafeReal := filepath.Join(tmp, "bad'dir")
	unsafeSub := filepath.Join(unsafeReal, "sub")
	if err := os.MkdirAll(unsafeSub, 0o700); err != nil {
		t.Fatal(err)
	}
	safeAlias := filepath.Join(tmp, "alias")
	if err := os.Symlink(unsafeReal, safeAlias); err != nil {
		t.Fatal(err)
	}
	unsafeTool := writeExec(t, unsafeReal, "tool", "#!/bin/sh\n")
	toolLink := filepath.Join(tmp, "tool-link")
	if err := os.Symlink(unsafeTool, toolLink); err != nil {
		t.Fatal(err)
	}
	colonDir := filepath.Join(tmp, "a:b")
	if err := os.Mkdir(colonDir, 0o700); err != nil {
		t.Fatal(err)
	}
	colonNix := writeExec(t, colonDir, "nix", "#!/bin/sh\n")

	cases := []struct {
		name   string
		mutate func(*Options)
		want   string
	}{
		{"empty run ID", func(o *Options) { o.RunID = "" }, "run ID is empty"},
		{
			"run ID with space",
			func(o *Options) { o.RunID = "run 1" },
			"unsafe character",
		},
		{
			"run ID with quote",
			func(o *Options) { o.RunID = "run'1" },
			"unsafe character",
		},
		{
			"relative runDir",
			func(o *Options) { o.RunDir = "rel" },
			"clean absolute path",
		},
		{
			"unclean runDir",
			func(o *Options) { o.RunDir = runDir + "/../run-1" },
			"clean absolute path",
		},
		{
			"root runDir",
			func(o *Options) { o.RunDir = "/" },
			"clean absolute path",
		},
		{
			"runDir with quote",
			func(o *Options) { o.RunDir = "/tmp/a'b" },
			"unsafe character",
		},
		{
			"runDir with newline",
			func(o *Options) { o.RunDir = "/tmp/a\nb" },
			"unsafe character",
		},
		{
			"missing runDir",
			func(o *Options) { o.RunDir = filepath.Join(tmp, "missing") },
			"resolving run directory",
		},
		{
			"symlink runDir",
			func(o *Options) { o.RunDir = dirLink },
			"real directory",
		},
		{
			"file checkoutDir",
			func(o *Options) { o.CheckoutDir = regularFile },
			"real directory",
		},
		{
			"symlink scratchDir",
			func(o *Options) { o.ScratchDir = dirLink },
			"real directory",
		},
		{
			"resolved dir has quote",
			func(o *Options) { o.CheckoutDir = filepath.Join(safeAlias, "sub") },
			"unsafe character",
		},
		{
			"runDir equals scratchDir",
			func(o *Options) { o.ScratchDir = runDir },
			"inside scratch directory",
		},
		{
			"runDir inside scratchDir",
			func(o *Options) {
				o.RunDir = scratchDir
				o.ScratchDir = runDir
			},
			"inside scratch directory",
		},
		{
			"runDir equals checkoutDir",
			func(o *Options) { o.CheckoutDir = runDir },
			"inside checkout directory",
		},
		{
			"checkoutDir equals scratchDir",
			func(o *Options) { o.ScratchDir = checkoutDir },
			"must not overlap",
		},
		{
			"scratchDir inside checkoutDir",
			func(o *Options) {
				nested := filepath.Join(checkoutDir, "nested-scratch")
				if err := os.MkdirAll(nested, 0o700); err != nil {
					t.Fatal(err)
				}
				o.ScratchDir = nested
			},
			"must not overlap",
		},
		{
			"relative gitDir",
			func(o *Options) { o.GitDir = "rel.git" },
			"clean absolute path",
		},
		{
			"gitDir with quote",
			func(o *Options) { o.GitDir = "/tmp/a'b.git" },
			"unsafe character",
		},
		{
			"missing gitDir",
			func(o *Options) { o.GitDir = filepath.Join(tmp, "missing.git") },
			"resolving git directory",
		},
		{
			"symlink gitDir",
			func(o *Options) { o.GitDir = dirLink },
			"real directory",
		},
		{
			"file gitDir",
			func(o *Options) { o.GitDir = regularFile },
			"real directory",
		},
		{
			"gitDir equals runDir",
			func(o *Options) { o.GitDir = runDir },
			"git and run directories must not overlap",
		},
		{
			"gitDir inside runDir",
			func(o *Options) {
				nested := filepath.Join(runDir, "nested.git")
				if err := os.MkdirAll(nested, 0o700); err != nil {
					t.Fatal(err)
				}
				o.GitDir = nested
			},
			"git and run directories must not overlap",
		},
		{
			"runDir inside gitDir",
			func(o *Options) { o.GitDir = filepath.Dir(runDir) },
			"git and run directories must not overlap",
		},
		{
			"gitDir equals scratchDir",
			func(o *Options) {
				sib := filepath.Join(t.TempDir(), "sib-scratch")
				if err := os.MkdirAll(sib, 0o700); err != nil {
					t.Fatal(err)
				}
				o.ScratchDir = sib
				o.GitDir = sib
			},
			"git and scratch directories must not overlap",
		},
		{
			"gitDir equals checkoutDir",
			func(o *Options) {
				sib := filepath.Join(t.TempDir(), "sib-checkout")
				if err := os.MkdirAll(sib, 0o700); err != nil {
					t.Fatal(err)
				}
				o.CheckoutDir = sib
				o.GitDir = sib
			},
			"git and checkout directories must not overlap",
		},
		{
			"relative sandbox-exec",
			func(o *Options) { o.SandboxExec = "sandbox-exec" },
			"clean absolute path",
		},
		{
			"missing sandbox-exec",
			func(o *Options) { o.SandboxExec = filepath.Join(tmp, "none") },
			"resolving sandbox-exec",
		},
		{
			"sandbox-exec resolves to quote",
			func(o *Options) { o.SandboxExec = toolLink },
			"unsafe character",
		},
		{
			"non-executable sandbox-exec",
			func(o *Options) { o.SandboxExec = regularFile },
			"not an executable file",
		},
		{
			"directory as nix",
			func(o *Options) { o.Nix = tmp },
			"not an executable file",
		},
		{
			"nix dir with colon",
			func(o *Options) { o.Nix = colonNix },
			"unsafe for PATH",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := valid()
			tc.mutate(&opts)
			_, err := Prepare(opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want substring %q", err, tc.want)
			}
		})
	}

	// Missing tools on PATH when SandboxExec or Nix is empty.
	t.Run("missing tools on PATH", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		opts := valid()
		opts.SandboxExec = ""
		if _, err := Prepare(opts); err == nil ||
			!strings.Contains(err.Error(), "locating sandbox-exec") {
			t.Errorf("got %v", err)
		}
		opts = valid()
		opts.Nix = ""
		if _, err := Prepare(opts); err == nil ||
			!strings.Contains(err.Error(), "locating nix") {
			t.Errorf("got %v", err)
		}
	})
}

// TestPrepareSymlinkAndPermissionGuards checks that Prepare refuses planted
// symlinks and non-regular files in scratchDir and runDir and propagates open
// or write errors cleanly.
func TestPrepareSymlinkAndPermissionGuards(t *testing.T) {
	sandboxExec, nixBin := fakeTools(t)

	t.Run("symlink inside scratchDir", func(t *testing.T) {
		runDir, checkoutDir, scratchDir := makeRunLayout(t)
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(scratchDir, "home")); err != nil {
			t.Fatal(err)
		}
		_, err := Prepare(Options{
			RunID: "r1", RunDir: runDir, CheckoutDir: checkoutDir,
			ScratchDir: scratchDir, SandboxExec: sandboxExec, Nix: nixBin,
		})
		if err == nil || !strings.Contains(err.Error(), "not a real directory") {
			t.Errorf("got %v", err)
		}
	})

	t.Run("symlink try.sb to control file", func(t *testing.T) {
		runDir, checkoutDir, scratchDir := makeRunLayout(t)
		gate := filepath.Join(runDir, "gate.json")
		if err := os.WriteFile(gate, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("gate.json",
			filepath.Join(runDir, profileName)); err != nil {
			t.Fatal(err)
		}
		_, err := Prepare(Options{
			RunID: "r2", RunDir: runDir, CheckoutDir: checkoutDir,
			ScratchDir: scratchDir, SandboxExec: sandboxExec, Nix: nixBin,
		})
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("got %v", err)
		}
		got, err := os.ReadFile(gate)
		if err != nil || string(got) != "keep" {
			t.Errorf("gate.json modified: %q %v", got, err)
		}
	})

	t.Run("symlink try.sh outside runDir", func(t *testing.T) {
		runDir, checkoutDir, scratchDir := makeRunLayout(t)
		target := filepath.Join(t.TempDir(), "victim")
		if err := os.WriteFile(target, []byte("safe"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(runDir, scriptName)); err != nil {
			t.Fatal(err)
		}
		_, err := Prepare(Options{
			RunID: "r3", RunDir: runDir, CheckoutDir: checkoutDir,
			ScratchDir: scratchDir, SandboxExec: sandboxExec, Nix: nixBin,
		})
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("got %v", err)
		}
		got, err := os.ReadFile(target)
		if err != nil || string(got) != "safe" {
			t.Errorf("outside target modified: %q %v", got, err)
		}
	})

	t.Run("unwritable scratchDir and runDir", func(t *testing.T) {
		runDir, checkoutDir, scratchDir := makeRunLayout(t)
		if err := os.Chmod(scratchDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(scratchDir, 0o700) })
		_, err := Prepare(Options{
			RunID: "r4", RunDir: runDir, CheckoutDir: checkoutDir,
			ScratchDir: scratchDir, SandboxExec: sandboxExec, Nix: nixBin,
		})
		if err == nil ||
			!strings.Contains(err.Error(), "preparing scratch directory") {
			t.Errorf("got %v", err)
		}

		if err := os.Chmod(scratchDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(runDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(runDir, 0o700) })
		_, err = Prepare(Options{
			RunID: "r5", RunDir: runDir, CheckoutDir: checkoutDir,
			ScratchDir: scratchDir, SandboxExec: sandboxExec, Nix: nixBin,
		})
		if err == nil ||
			!strings.Contains(err.Error(), "writing sandbox files") {
			t.Errorf("got %v", err)
		}
	})

	// Whitebox checks for missing or closed os.Root error paths.
	t.Run("internal root errors", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing")
		if err := prepareScratch(missing); err == nil {
			t.Error("prepareScratch succeeded on missing dir")
		}
		if err := writeRunnerFiles(missing, templateData{}); err == nil {
			t.Error("writeRunnerFiles succeeded on missing dir")
		}
		root, err := os.OpenRoot(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := root.Close(); err != nil {
			t.Fatal(err)
		}
		if err := ensurePrivateDir(root, "home"); err == nil {
			t.Error("ensurePrivateDir succeeded on closed root")
		}
	})
}

// TestTryScriptArgumentGuardAndNoHostExpansion verifies that try.sh refuses
// wrong argument counts, missing "--", or empty commands without running
// sandbox-exec, and never evaluates shell metacharacters on the host.
func TestTryScriptArgumentGuardAndNoHostExpansion(t *testing.T) {
	runDir, checkoutDir, scratchDir := makeRunLayout(t)
	logDir := t.TempDir()
	calledLog := filepath.Join(logDir, "called.log")
	_, nixBin := fakeTools(t)
	recordExec := writeExec(t, logDir, "sandbox-exec", "#!/bin/sh\n"+
		"for arg in \"$@\"; do\n"+
		"  printf '%s\\n' \"$arg\" >> '"+calledLog+"'\n"+
		"done\n")

	runner, err := Prepare(Options{
		RunID: "arg-guard", RunDir: runDir, CheckoutDir: checkoutDir,
		ScratchDir: scratchDir, SandboxExec: recordExec, Nix: nixBin,
	})
	if err != nil {
		t.Fatal(err)
	}

	badArgs := [][]string{
		nil,
		{"--"},
		{"echo hi"},
		{"-c", "echo hi"},
		{"--", ""},
		{"--", "echo hi", "extra"},
	}
	for _, args := range badArgs {
		cmd := exec.CommandContext(t.Context(), runner.TryPath, args...)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Errorf("try.sh %q unexpectedly succeeded: %s", args, out)
		}
		if !strings.Contains(string(out), "usage: try.sh -- <command>") {
			t.Errorf("try.sh %q stderr = %q", args, out)
		}
	}
	if _, err := os.Stat(calledLog); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("sandbox-exec ran on invalid try.sh args: %v", err)
	}

	// Pass dangerous shell metacharacters; host shell must not evaluate them.
	pwned := filepath.Join(logDir, "pwned")
	payload := "$(touch '" + pwned + "'); `touch '" + pwned + "'`; -e"
	cmd := exec.CommandContext(t.Context(), runner.TryPath, "--", payload)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("try.sh failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(pwned); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("host shell evaluated payload: %v", err)
	}
	logged, err := os.ReadFile(calledLog)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(logged), "\n"), "\n")
	if len(lines) < 3 || lines[0] != "-f" || lines[1] != runner.ProfilePath ||
		lines[len(lines)-1] != payload {
		t.Fatalf("sandbox-exec received unexpected args: %q", lines)
	}
}

// TestRunSuccessNonZeroAndEnvIsolation checks that Run passes clean isolated
// environment variables, never leaks parent secrets (GITHUB_TOKEN,
// LINEAR_API_KEY) either to sandbox-exec or to the inner command, sets cwd to
// CheckoutDir, and returns separate stdout, stderr and exit codes.
func TestRunSuccessNonZeroAndEnvIsolation(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "fake-github-secret-value")
	t.Setenv("LINEAR_API_KEY", "fake-linear-secret-value")
	t.Setenv("ZK_HOST_SECRET", "fake-host-secret-value")

	runDir, checkoutDir, scratchDir := makeRunLayout(t)
	toolDir := t.TempDir()
	envLog := filepath.Join(toolDir, "outer-env.txt")
	pwdLog := filepath.Join(toolDir, "outer-pwd.txt")
	// Fake sandbox-exec records its own inherited env and working directory
	// before try.sh changes directory or runs env -i.
	sandboxExec := writeExec(t, toolDir, "sandbox-exec", "#!/bin/sh\n"+
		"env > '"+envLog+"'\n"+
		"pwd > '"+pwdLog+"'\n"+
		"shift 2\n"+
		"exec \"$@\"\n")
	nixBin := writeExec(t, toolDir, "nix", "#!/bin/sh\necho nix-ran\n")

	runner, err := Prepare(Options{
		RunID: "env-iso", RunDir: runDir, CheckoutDir: checkoutDir,
		ScratchDir: scratchDir, SandboxExec: sandboxExec, Nix: nixBin,
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := Run(t.Context(), runner,
		"pwd; env; nix; echo err-line >&2")
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 || res.Killed {
		t.Fatalf("unexpected result: %+v", res)
	}
	if string(res.Stderr) != "err-line\n" {
		t.Errorf("stderr = %q, want %q", res.Stderr, "err-line\n")
	}

	outerEnv, err := os.ReadFile(envLog)
	if err != nil {
		t.Fatal(err)
	}
	outerPwd, err := os.ReadFile(pwdLog)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(outerPwd)); got != runner.CheckoutDir {
		t.Errorf("sandbox-exec initial cwd = %q, want %q",
			got, runner.CheckoutDir)
	}
	for _, secret := range []string{
		"GITHUB_TOKEN", "LINEAR_API_KEY", "ZK_HOST_SECRET",
		"fake-github-secret-value", "fake-linear-secret-value",
	} {
		if strings.Contains(string(outerEnv), secret) {
			t.Errorf("sandbox-exec inherited %q:\n%s", secret, outerEnv)
		}
		if strings.Contains(string(res.Stdout), secret) {
			t.Errorf("inner command saw %q:\n%s", secret, res.Stdout)
		}
	}

	stdout := string(res.Stdout)
	realNixDir, err := filepath.EvalSymlinks(toolDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		runner.CheckoutDir + "\n",
		"HOME=" + filepath.Join(runner.ScratchDir, "home") + "\n",
		"TMPDIR=" + filepath.Join(runner.ScratchDir, "tmp") + "\n",
		"XDG_CACHE_HOME=" + filepath.Join(runner.ScratchDir, "cache") + "\n",
		"GOMODCACHE=" + filepath.Join(runner.ScratchDir, "gomod") + "\n",
		"GOCACHE=" + filepath.Join(runner.ScratchDir, "gocache") + "\n",
		"CI=1\n",
		"PATH=" + realNixDir + ":" + systemPath + "\n",
		"nix-ran\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout missing %q:\n%s", want, stdout)
		}
	}

	// Direct invocation of try.sh with secrets in caller env must still strip
	// them via /usr/bin/env -i.
	directCmd := exec.CommandContext(t.Context(), runner.TryPath, "--", "env")
	directCmd.Env = []string{
		"PATH=" + systemPath,
		"GITHUB_TOKEN=fake-github-secret-value",
		"LINEAR_API_KEY=fake-linear-secret-value",
	}
	directOut, err := directCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"GITHUB_TOKEN", "LINEAR_API_KEY"} {
		if strings.Contains(string(directOut), secret) {
			t.Errorf("direct try.sh leaked %q:\n%s", secret, directOut)
		}
	}

	// Non-zero exit returns ExitCode without an infrastructure error.
	failRes, err := Run(t.Context(), runner,
		"echo partial; echo boom >&2; exit 7")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if failRes.ExitCode != 7 || failRes.Killed ||
		string(failRes.Stdout) != "partial\n" ||
		string(failRes.Stderr) != "boom\n" {
		t.Fatalf("unexpected non-zero result: %+v", failRes)
	}
}

// TestRunErrorsAndProcessGroupCleanup checks Run input errors, missing binary,
// pre-canceled context, mid-run cancellation killing a child process group
// without affecting a concurrent run, and post-exit cleanup of stray children.
func TestRunErrorsAndProcessGroupCleanup(t *testing.T) {
	if _, err := Run(t.Context(), Runner{TryPath: "rel"}, "true"); err == nil {
		t.Error("Run accepted relative TryPath")
	}
	if _, err := Run(
		t.Context(), Runner{TryPath: "/bin/true"}, "true",
	); err == nil {
		t.Error("Run accepted empty CheckoutDir")
	}
	if _, err := Run(
		t.Context(), Runner{TryPath: "/bin/true", CheckoutDir: "rel"}, "true",
	); err == nil {
		t.Error("Run accepted relative CheckoutDir")
	}
	validCheckout := t.TempDir()
	if _, err := Run(
		t.Context(),
		Runner{TryPath: "/bin/true", CheckoutDir: validCheckout},
		"  ",
	); err == nil {
		t.Error("Run accepted empty command")
	}
	missing := filepath.Join(t.TempDir(), "missing-try.sh")
	if _, err := Run(
		t.Context(),
		Runner{TryPath: missing, CheckoutDir: validCheckout},
		"true",
	); err == nil ||
		!strings.Contains(err.Error(), "running sandbox command") {
		t.Errorf("missing try.sh: got %v", err)
	}

	runDir1, checkoutDir1, scratchDir1 := makeRunLayout(t)
	runDir2, checkoutDir2, scratchDir2 := makeRunLayout(t)
	sandboxExec, nixBin := fakeTools(t)
	runner1, err := Prepare(Options{
		RunID: "cancel-1", RunDir: runDir1, CheckoutDir: checkoutDir1,
		ScratchDir: scratchDir1, SandboxExec: sandboxExec, Nix: nixBin,
	})
	if err != nil {
		t.Fatal(err)
	}
	runner2, err := Prepare(Options{
		RunID: "cancel-2", RunDir: runDir2, CheckoutDir: checkoutDir2,
		ScratchDir: scratchDir2, SandboxExec: sandboxExec, Nix: nixBin,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Pre-canceled and already-expired contexts return interrupted with
	// ExitCode -1 and no kill.
	preCtx, preCancel := context.WithCancel(t.Context())
	preCancel()
	preRes, err := Run(preCtx, runner1, "echo never")
	if !errors.Is(err, context.Canceled) ||
		preRes.ExitCode != -1 || preRes.Killed {
		t.Fatalf("pre-canceled: res=%+v err=%v", preRes, err)
	}
	expCtx, expCancel := context.WithDeadline(
		t.Context(), time.Now().Add(-time.Second),
	)
	defer expCancel()
	expRes, err := Run(expCtx, runner1, "echo never")
	if !errors.Is(err, context.DeadlineExceeded) ||
		expRes.ExitCode != -1 || expRes.Killed {
		t.Fatalf("expired: res=%+v err=%v", expRes, err)
	}

	// Mid-run cancellation kills runner1 and its child while runner2 survives.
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
	type runOut struct {
		res Result
		err error
	}
	done1 := make(chan runOut, 1)
	go func() {
		cmd := "(sh -c 'echo $$ > \"" + r1PidFile + "\"; echo ok > \"" +
			r1Ready + "\"; read -r _ < \"" + r1Never + "\"') & wait"
		res, err := Run(ctx1, runner1, cmd)
		done1 <- runOut{res, err}
	}()

	done2 := make(chan runOut, 1)
	go func() {
		cmd := "echo ready > '" + r2Ready + "'; read -r _ < '" +
			r2Release + "'; echo runner2-ok"
		res, err := Run(t.Context(), runner2, cmd)
		done2 <- runOut{res, err}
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
	waitDead(t, childPID)

	if err := os.WriteFile(r2Release, []byte("go\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out2 := <-done2
	if out2.err != nil || out2.res.ExitCode != 0 || out2.res.Killed ||
		string(out2.res.Stdout) != "runner2-ok\n" {
		t.Fatalf("concurrent runner2 affected: res=%+v err=%v",
			out2.res, out2.err)
	}

	// Post-exit sweep kills a stray background child left after exit 0.
	strayReady := makeFIFO(runner1.ScratchDir, "stray-ready")
	strayNever := makeFIFO(runner1.ScratchDir, "stray-never")
	strayPidFile := filepath.Join(runner1.ScratchDir, "stray.pid")
	strayCmd := "(sh -c 'echo $$ > \"" + strayPidFile + "\"; echo ok > \"" +
		strayReady + "\"; read -r _ < \"" + strayNever +
		"\"') </dev/null >/dev/null 2>&1 &\ncat '" + strayReady + "'"
	strayRes, err := Run(t.Context(), runner1, strayCmd)
	if err != nil || strayRes.ExitCode != 0 || !strayRes.Killed {
		t.Fatalf("stray cleanup: res=%+v err=%v", strayRes, err)
	}
	strayBytes, err := os.ReadFile(strayPidFile)
	if err != nil {
		t.Fatal(err)
	}
	strayPID, err := strconv.Atoi(strings.TrimSpace(string(strayBytes)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(strayPID, syscall.SIGKILL) })
	waitDead(t, strayPID)
}

// TestRemoveScratch checks that RemoveScratch removes read-only nested trees
// (such as Go's 0555 module cache) and 0000 directories without following
// symlinks into outside folders, is idempotent on missing paths, and refuses
// invalid or symlinked roots.
func TestRemoveScratch(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "keep.txt")
	if err := os.WriteFile(outsideFile, []byte("intact"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(outside, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(outside, 0o700) })

	scratch := filepath.Join(t.TempDir(), "scratch")
	roDir := filepath.Join(scratch, "gomod", "example.com@v1.0.0", "pkg")
	zeroDir := filepath.Join(scratch, "tmp", "locked")
	for _, dir := range []string{roDir, zeroDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(
		filepath.Join(roDir, "mod.go"), []byte("package pkg\n"), 0o444,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(scratch, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roDir, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(roDir), 0o555); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(zeroDir, 0o000); err != nil {
		t.Fatal(err)
	}

	if err := RemoveScratch(scratch); err != nil {
		t.Fatalf("RemoveScratch failed: %v", err)
	}
	if _, err := os.Lstat(scratch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scratch still exists: %v", err)
	}

	// Outside target linked from inside scratch must stay untouched and 0555.
	outInfo, err := os.Lstat(outside)
	if err != nil || outInfo.Mode().Perm() != 0o555 {
		t.Errorf("outside dir altered: info=%v err=%v", outInfo, err)
	}
	if data, err := os.ReadFile(outsideFile); err != nil ||
		string(data) != "intact" {
		t.Errorf("outside file altered: %q %v", data, err)
	}

	// Idempotent when scratchDir or its parent does not exist.
	if err := RemoveScratch(scratch); err != nil {
		t.Errorf("second RemoveScratch: %v", err)
	}
	missingParent := filepath.Join(t.TempDir(), "no-parent", "scratch")
	if err := RemoveScratch(missingParent); err != nil {
		t.Errorf("missing parent RemoveScratch: %v", err)
	}

	// Invalid paths, file parent, symlink root, regular file root, and closed
	// internal root error branch.
	if err := RemoveScratch("relative"); err == nil {
		t.Error("RemoveScratch accepted relative path")
	}
	fileParent := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(fileParent, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveScratch(filepath.Join(fileParent, "child")); err == nil ||
		!strings.Contains(err.Error(), "opening scratch parent") {
		t.Errorf("file parent: got %v", err)
	}
	if err := RemoveScratch(fileParent); err == nil ||
		!strings.Contains(err.Error(), "real directory") {
		t.Errorf("regular file: got %v", err)
	}
	linkRoot := filepath.Join(t.TempDir(), "link-scratch")
	if err := os.Symlink(outside, linkRoot); err != nil {
		t.Fatal(err)
	}
	if err := RemoveScratch(linkRoot); err == nil ||
		!strings.Contains(err.Error(), "real directory") {
		t.Errorf("symlink root: got %v", err)
	}
	if _, err := os.Lstat(outside); err != nil {
		t.Errorf("symlink root touched outside target: %v", err)
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	if err := unlockDir(root, "missing"); err == nil {
		t.Error("unlockDir succeeded on missing subdir")
	}
}
