//go:build darwin && local

package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// compileProcProbe builds testdata/proc_probe.c with cc into a temporary
// directory and returns its executable path.
func compileProcProbe(t *testing.T) string {
	t.Helper()
	src := filepath.Join("testdata", "proc_probe.c")
	bin := filepath.Join(t.TempDir(), "proc_probe")
	runHost(t, ".", "cc", "-Wall", "-Wextra", "-Werror", "-O2", src, "-o", bin)
	return bin
}

// copyProbeToScratch copies the compiled non-setuid probe binary into
// runner's writable scratch directory so Seatbelt allows executing it without
// changing the profile.
func copyProbeToScratch(t *testing.T, src string, runner Runner) string {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(runner.ScratchDir, "proc_probe")
	if err := os.WriteFile(dst, data, 0o700); err != nil {
		t.Fatal(err)
	}
	return dst
}

func makeIsolationRunner(t *testing.T, id string) Runner {
	t.Helper()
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
	runner, err := Prepare(Options{
		RunID:       id,
		RunDir:      runDir,
		CheckoutDir: checkoutDir,
		ScratchDir:  scratchDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	return runner
}

func makeIsolationFIFO(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func readFIFOLine(t *testing.T, fifo string, done <-chan struct{}) string {
	t.Helper()
	type readResult struct {
		text string
		err  error
	}
	ch := make(chan readResult, 1)
	go func() {
		data, err := os.ReadFile(fifo)
		ch <- readResult{strings.TrimSpace(string(data)), err}
	}()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case res := <-ch:
		if res.err != nil {
			t.Fatalf("reading %s: %v", fifo, res.err)
		}
		return res.text
	case <-done:
		t.Fatalf("holder exited before writing %s", fifo)
	case <-timer.C:
		t.Fatalf("timed out waiting for %s", fifo)
	}
	return ""
}

func releaseFIFO(path string) {
	f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return
	}
	_ = f.Close()
}

// assertIORegBlocked confirms /usr/sbin/ioreg succeeds outside the sandbox
// (positive control independent of any USB client name) and fails with empty
// stdout inside the sandbox.
func assertIORegBlocked(t *testing.T, runner Runner) {
	t.Helper()
	for _, flag := range []string{"-w0", "-l"} {
		cmd := exec.CommandContext(t.Context(), "/usr/sbin/ioreg", flag)
		out, err := cmd.Output()
		if err != nil || len(out) == 0 {
			t.Fatalf("host ioreg %s positive control failed: len=%d err=%v", flag, len(out), err)
		}
		res, err := Run(t.Context(), runner, "/usr/sbin/ioreg "+flag)
		if err != nil {
			t.Fatalf("sandbox ioreg %s error: %v", flag, err)
		}
		if res.ExitCode == 0 || len(res.Stdout) != 0 {
			t.Errorf(
				"sandbox ioreg %s not blocked: exit=%d stdout_len=%d stderr=%q",
				flag, res.ExitCode, len(res.Stdout), res.Stderr,
			)
		}
	}
}

func assertNoSecretMarkers(t *testing.T, label string, res Result, arg, env string) {
	t.Helper()
	combined := string(res.Stdout) + "\n" + string(res.Stderr)
	for _, secret := range []string{arg, env} {
		if strings.Contains(combined, secret) {
			t.Errorf("%s leaked marker %q", label, secret)
		}
	}
}

// TestLocalOutsideProcessIsolation proves an ordinary non-setuid,
// non-Apple-system program inside the macOS sandbox cannot inspect or signal
// an outside host process or query I/O Kit, while inspecting its own self,
// child, and reparented orphan grandchild succeeds.
func TestLocalOutsideProcessIsolation(t *testing.T) {
	_ = nixSystem(t)
	probeBin := compileProcProbe(t)
	runner := makeIsolationRunner(t, "local-outside-proc")
	confinedProbe := copyProbeToScratch(t, probeBin, runner)

	const (
		secretArg = "outside-marker-999"
		secretEnv = "must-not-leak-outside"
	)
	fifoDir := t.TempDir()
	ready := makeIsolationFIFO(t, fifoDir, "ready")
	hold := makeIsolationFIFO(t, fifoDir, "hold")
	outCtx, outCancel := context.WithCancel(t.Context())
	defer outCancel()
	outside := exec.CommandContext(
		outCtx, probeBin, "hold", ready, hold, "--secret-arg="+secretArg,
	)
	outside.Env = []string{
		"PATH=" + systemPath,
		"OUTSIDE_SECRET=" + secretEnv,
	}
	if err := outside.Start(); err != nil {
		t.Fatal(err)
	}
	var outsideErr error
	outsideDone := make(chan struct{})
	go func() {
		outsideErr = outside.Wait()
		close(outsideDone)
	}()
	t.Cleanup(func() {
		releaseFIFO(hold)
		outCancel()
		select {
		case <-outsideDone:
		case <-time.After(5 * time.Second):
		}
	})

	pidText := readFIFOLine(t, ready, outsideDone)
	outsidePID, err := strconv.Atoi(pidText)
	if err != nil {
		t.Fatal(err)
	}
	outsidePPID := os.Getpid()

	// Positive control: the exact same probe succeeds outside the sandbox.
	allowOut := runHost(
		t, ".", probeBin, "probe", "allow",
		strconv.Itoa(outsidePID), strconv.Itoa(outsidePPID), secretArg, secretEnv,
	)
	if allowOut != "" {
		t.Logf("allow control output: %s", allowOut)
	}

	// Confined check: every inspection and signal attempt fails with EPERM,
	// no marker leaks, and same-sandbox self/child/orphan checks succeed.
	denyCmd := "'" + confinedProbe + "' probe deny " +
		strconv.Itoa(outsidePID) + " " + strconv.Itoa(outsidePPID) +
		" '" + secretArg + "' '" + secretEnv + "'"
	res, err := Run(t.Context(), runner, denyCmd)
	if err != nil {
		t.Fatal(err)
	}
	assertNoSecretMarkers(t, "outside probe", res, secretArg, secretEnv)
	if res.ExitCode != 0 {
		t.Fatalf(
			"outside isolation probe failed: exit=%d\nstdout:\n%s\nstderr:\n%s",
			res.ExitCode, res.Stdout, res.Stderr,
		)
	}
	assertIORegBlocked(t, runner)

	if err := syscall.Kill(outsidePID, 0); err != nil {
		t.Fatalf("outside process did not survive confined signal attempt: %v", err)
	}
	releaseFIFO(hold)
	<-outsideDone
	if outsideErr != nil {
		t.Fatalf("outside process exited uncleanly: %v", outsideErr)
	}
}

// TestLocalConcurrentSandboxProcessIsolation runs two concurrent real macOS
// sandboxes and proves one cannot inspect or signal the other or query I/O Kit,
// while both inspect their own self, child, and reparented orphan cleanly.
func TestLocalConcurrentSandboxProcessIsolation(t *testing.T) {
	_ = nixSystem(t)
	probeBin := compileProcProbe(t)
	runner1 := makeIsolationRunner(t, "local-concurrent-proc-1")
	runner2 := makeIsolationRunner(t, "local-concurrent-proc-2")
	probe1 := copyProbeToScratch(t, probeBin, runner1)
	probe2 := copyProbeToScratch(t, probeBin, runner2)

	const (
		secretArg = "sandbox2-marker-999"
		secretEnv = "must-not-leak-sandbox2"
	)
	r2Ready := makeIsolationFIFO(t, runner2.ScratchDir, "ready")
	r2Hold := makeIsolationFIFO(t, runner2.ScratchDir, "hold")
	ctx2, cancel2 := context.WithCancel(t.Context())
	defer cancel2()
	type runOutcome struct {
		res Result
		err error
	}
	var out2 runOutcome
	done2 := make(chan struct{})
	go func() {
		cmd := "env SANDBOX2_SECRET='" + secretEnv + "' '" + probe2 +
			"' hold-with-self '" + r2Ready + "' '" + r2Hold +
			"' '--secret-arg=" + secretArg + "'"
		res, err := Run(ctx2, runner2, cmd)
		out2 = runOutcome{res, err}
		close(done2)
	}()
	t.Cleanup(func() {
		releaseFIFO(r2Hold)
		cancel2()
		select {
		case <-done2:
		case <-time.After(5 * time.Second):
		}
	})

	fields := strings.Fields(readFIFOLine(t, r2Ready, done2))
	if len(fields) != 2 {
		t.Fatalf("expected '<pid> <ppid>' from sandbox 2, got %q", fields)
	}
	sb2PID, err := strconv.Atoi(fields[0])
	if err != nil {
		t.Fatal(err)
	}
	sb2PPID, err := strconv.Atoi(fields[1])
	if err != nil {
		t.Fatal(err)
	}

	// Confined runner1 tries every inspection and signal route against runner2.
	denyCmd := "'" + probe1 + "' probe deny " +
		strconv.Itoa(sb2PID) + " " + strconv.Itoa(sb2PPID) +
		" '" + secretArg + "' '" + secretEnv + "'"
	res1, err := Run(t.Context(), runner1, denyCmd)
	if err != nil {
		t.Fatal(err)
	}
	assertNoSecretMarkers(t, "concurrent probe", res1, secretArg, secretEnv)
	if res1.ExitCode != 0 {
		t.Fatalf(
			"concurrent isolation probe failed: exit=%d\nstdout:\n%s\nstderr:\n%s",
			res1.ExitCode, res1.Stdout, res1.Stderr,
		)
	}
	assertIORegBlocked(t, runner1)

	if err := syscall.Kill(sb2PID, 0); err != nil {
		t.Fatalf("sandbox 2 process did not survive runner1 signal attempt: %v", err)
	}
	releaseFIFO(r2Hold)
	<-done2
	if out2.err != nil || out2.res.ExitCode != 0 || out2.res.Killed {
		t.Fatalf(
			"sandbox 2 finished uncleanly: exit=%d killed=%v err=%v\nstderr:\n%s",
			out2.res.ExitCode, out2.res.Killed, out2.err, out2.res.Stderr,
		)
	}
}
