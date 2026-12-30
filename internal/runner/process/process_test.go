package process

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const (
	helperEnv  = "ZK_AI_TEST_HELPER"
	systemPath = "/usr/bin:/bin:/usr/sbin:/sbin"
)

// TestHelperProcess runs inside child subprocesses launched by process tests
// to exercise graceful SIGTERM, SIGTERM-trapping SIGKILL escalation, setpgid
// children, setsid grandchildren, same-session orphans, and unrelated sibling
// processes without external OS tools or time.Sleep.
func TestHelperProcess(t *testing.T) {
	mode := os.Getenv(helperEnv)
	if mode == "" {
		return
	}
	readyPath := os.Getenv("ZK_AI_READY_FILE")
	switch mode {
	case "graceful":
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, unix.SIGTERM)
		writeReady(t, readyPath, strconv.Itoa(os.Getpid()))
		<-ch
		os.Exit(0)
	case "stubborn-tree":
		ch := make(chan os.Signal, 4)
		signal.Notify(ch, unix.SIGTERM)
		pgChild := startSubHelper(t, "stubborn-leaf", false)
		sidChild := startSubHelper(t, "stubborn-leaf", true)
		line := strconv.Itoa(os.Getpid()) + " " +
			strconv.Itoa(pgChild.Process.Pid) + " " +
			strconv.Itoa(sidChild.Process.Pid)
		writeReady(t, readyPath, line)
		for range ch {
		}
	case "exits-leaving-child":
		startSameSessionHelper(t, "graceful", readyPath)
		os.Exit(0)
	case "exits-leaving-stubborn":
		startSameSessionHelper(t, "stubborn-leaf", readyPath)
		os.Exit(0)
	case "late-child":
		ch := make(chan os.Signal, 4)
		signal.Notify(ch, unix.SIGTERM)
		never := os.Getenv("ZK_AI_NEVER_FIFO")
		writeReady(t, readyPath, strconv.Itoa(os.Getpid()))
		<-ch
		<-time.After(40 * time.Millisecond)
		cmd := exec.CommandContext(
			context.Background(), "/bin/sh", "-c",
			`trap "" TERM; read -r line < "$1"`, "late", never,
		)
		cmd.Env = []string{"PATH=" + systemPath}
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		for range ch {
		}
	case "stubborn-leaf":
		ch := make(chan os.Signal, 4)
		signal.Notify(ch, unix.SIGTERM)
		writeReady(t, readyPath, strconv.Itoa(os.Getpid()))
		for range ch {
		}
	case "unrelated":
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, unix.SIGTERM)
		writeReady(t, readyPath, strconv.Itoa(os.Getpid()))
		<-ch
		os.Exit(0)
	}
}

func startSameSessionHelper(t *testing.T, mode, readyPath string) {
	t.Helper()
	cmd := exec.CommandContext(
		context.Background(), os.Args[0], "-test.run=^TestHelperProcess$",
	)
	cmd.Env = []string{
		helperEnv + "=" + mode,
		"ZK_AI_READY_FILE=" + readyPath,
		"PATH=" + systemPath,
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
}

func startSubHelper(t *testing.T, mode string, setsid bool) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(
		context.Background(), os.Args[0], "-test.run=^TestHelperProcess$",
	)
	cmd.Env = []string{helperEnv + "=" + mode, "PATH=" + systemPath}
	if setsid {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	} else {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd
}

func writeReady(t *testing.T, fifoPath, text string) {
	t.Helper()
	if fifoPath == "" {
		return
	}
	f, err := os.OpenFile(fifoPath, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(text + "\n")
	_ = f.Close()
}

func readFifoLine(t *testing.T, fifoPath string) string {
	t.Helper()
	ch := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		data, err := os.ReadFile(fifoPath)
		if err != nil {
			errCh <- err
			return
		}
		ch <- strings.TrimSpace(string(data))
	}()
	select {
	case err := <-errCh:
		t.Fatal(err)
	case line := <-ch:
		return line
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting on %s", fifoPath)
	}
	return ""
}

func makeFifo(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func makeFakeScript(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-reviewer")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestAbortBeforeReleaseNeverStartsProgram checks that closing the release
// pipe (EOF before "go") exits cleanly without starting the reviewer or writing
// ended, and that a second Release/Abort returns an error.
func TestAbortBeforeReleaseNeverStartsProgram(t *testing.T) {
	sentinel := filepath.Join(t.TempDir(), "ran")
	prog := makeFakeScript(t, "#!/bin/sh\n: > "+sentinel+"\n")
	outDir := filepath.Join(t.TempDir(), "out")
	p, err := StartSession(t.Context(), SessionSpec{
		RunID: "abort-1", Program: prog, Dir: t.TempDir(),
		OutputDir: outDir, Env: []string{"PATH=" + systemPath},
	})
	if err != nil {
		t.Fatalf("startSession: %v", err)
	}
	if err := p.Abort(); err != nil {
		t.Fatalf("Abort: %v", err)
	}
	if err := p.Abort(); err == nil {
		t.Error("second Abort succeeded")
	}
	if err := p.Release(); err == nil {
		t.Error("Release after Abort succeeded")
	}
	if alive, err := IsAlive(p.Identity); err != nil || alive {
		t.Errorf("after Abort IsAlive: alive=%v err=%v", alive, err)
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Errorf("program ran despite Abort: %v", err)
	}
	if _, ok, err := ReadEnded(outDir, "abort-1"); err != nil || ok {
		t.Errorf("ended written despite Abort: ok=%v err=%v", ok, err)
	}
}

func TestStartSessionValidationAndErrors(t *testing.T) {
	valid := SessionSpec{
		RunID: "r1", Program: "/bin/true", Dir: t.TempDir(),
		OutputDir: filepath.Join(t.TempDir(), "out"),
		Env:       []string{"PATH=" + systemPath},
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := StartSession(canceled, valid); err == nil {
		t.Error("canceled ctx succeeded")
	}

	cases := map[string]func(*SessionSpec){
		"empty run id":        func(s *SessionSpec) { s.RunID = "" },
		"slash run id":        func(s *SessionSpec) { s.RunID = "a/b" },
		"quote run id":        func(s *SessionSpec) { s.RunID = `a"b` },
		"rel program":         func(s *SessionSpec) { s.Program = "true" },
		"double slash prog":   func(s *SessionSpec) { s.Program = "//" },
		"dot root dir":        func(s *SessionSpec) { s.Dir = "/." },
		"dotdot root out dir": func(s *SessionSpec) { s.OutputDir = "/a/.." },
		"rel dir":             func(s *SessionSpec) { s.Dir = "ws" },
		"rel output dir":      func(s *SessionSpec) { s.OutputDir = "out" },
		"nil env":             func(s *SessionSpec) { s.Env = nil },
	}
	for name, mutate := range cases {
		spec := valid
		spec.OutputDir = filepath.Join(t.TempDir(), "out")
		mutate(&spec)
		if _, err := StartSession(t.Context(), spec); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}

	// OutputDir blocked by regular file -> openRunFiles MkdirAll fails.
	filePath := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(filePath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	spec := valid
	spec.OutputDir = filepath.Join(filePath, "child")
	if _, err := StartSession(t.Context(), spec); err == nil {
		t.Error("file parent for outputDir succeeded")
	}

	// Pre-existing err.txt in OutputDir fails O_EXCL after out.json opens
	// (covering closeIf(non-nil)), and mode 0000 dir fails os.OpenRoot.
	reuseDir := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(reuseDir, ErrFile), nil, 0o600,
	); err != nil {
		t.Fatal(err)
	}
	spec = valid
	spec.OutputDir = reuseDir
	if _, err := StartSession(t.Context(), spec); err == nil {
		t.Error("reused outputDir succeeded")
	}
	noPermDir := t.TempDir()
	if err := os.Chmod(noPermDir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(noPermDir, 0o700) })
	spec = valid
	spec.OutputDir = noPermDir
	if _, err := StartSession(t.Context(), spec); err == nil {
		t.Error("unreadable outputDir succeeded")
	}

	// Non-existent working dir causes cmd.Start() to fail cleanly.
	spec = valid
	spec.Dir = filepath.Join(t.TempDir(), "no-such-dir")
	spec.OutputDir = filepath.Join(t.TempDir(), "out-missing-dir")
	if _, err := StartSession(t.Context(), spec); err == nil {
		t.Error("missing working dir succeeded")
	}

	// verifiedSession error branches.
	if _, err := verifiedSession(processInfo{}, false, 10); err == nil {
		t.Error("verifiedSession accepted dead process")
	}
	if _, err := verifiedSession(
		processInfo{PID: 10, SID: 9, StartTime: "1.0"}, true, 10,
	); err == nil {
		t.Error("verifiedSession accepted wrong SID")
	}
}

// TestSessionOutlivesParentContext checks that cancelling the context passed
// to StartSession does NOT terminate the independent session (service
// replacement leaves live runs alone).
func TestSessionOutlivesParentContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	outDir := filepath.Join(t.TempDir(), "out")
	prog := makeFakeScript(t, "#!/bin/sh\necho '{\"status\":\"SUCCESS\"}'\n")
	p, err := StartSession(ctx, SessionSpec{
		RunID: "outlive-1", Program: prog, Dir: t.TempDir(),
		OutputDir: outDir, Env: []string{"PATH=" + systemPath},
	})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := p.Release(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("independent session did not finish")
	}
	rec, ok, err := ReadEnded(outDir, "outlive-1")
	if err != nil || !ok || rec.ExitCode != 0 {
		t.Fatalf("ReadEnded: rec=%+v ok=%v err=%v", rec, ok, err)
	}
}

// TestStopGracefulStubbornDescendantsAndIsolation verifies graceful SIGTERM,
// SIGKILL escalation across setpgid/setsid descendants, unrelated visitor
// isolation, reused-PID non-signalling, and survivor reporting on cancellation.
func TestStopGracefulStubbornDescendantsAndIsolation(t *testing.T) {
	workspace := t.TempDir()

	// Start an unrelated visitor process with cwd == workspace.
	visitorFifo := makeFifo(t, "visitor")
	visitor := exec.CommandContext(
		t.Context(), os.Args[0], "-test.run=^TestHelperProcess$",
	)
	visitor.Dir = workspace
	visitor.Env = []string{
		helperEnv + "=unrelated",
		"ZK_AI_READY_FILE=" + visitorFifo,
		"PATH=" + systemPath,
	}
	visitor.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := visitor.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = visitor.Process.Kill()
		_ = visitor.Wait()
	})
	readFifoLine(t, visitorFifo)
	visitorInfo, ok, err := readProcess(visitor.Process.Pid)
	if err != nil || !ok {
		t.Fatalf("readProcess(visitor): ok=%v err=%v", ok, err)
	}
	visitorID := Identity{
		PID: visitorInfo.PID, SessionID: visitorInfo.SID,
		StartTime: visitorInfo.StartTime,
	}

	// Reused-PID simulation: right PID and SID, WRONG StartTime -> ZERO signal
	// (both via Stop's boot guard and same-boot seedOwned identity check).
	preBoot := "0.000001"
	if strings.Contains(visitorID.StartTime, ":") {
		preBoot = "old-boot:1"
	}
	reusedID := Identity{
		PID: visitorID.PID, SessionID: visitorID.SessionID,
		StartTime: preBoot,
	}
	res, err := Stop(t.Context(), reusedID)
	if err != nil || res.Matched || !res.Stopped {
		t.Fatalf("Stop(reusedID): res=%+v err=%v", res, err)
	}
	// Corrupted StartTime fails Stop explicitly instead of reporting Stopped.
	corruptID := Identity{
		PID: visitorID.PID, SessionID: visitorID.SessionID,
		StartTime: "corrupt-start-time",
	}
	if cRes, cErr := Stop(t.Context(), corruptID); cErr == nil || cRes.Stopped {
		t.Fatalf("Stop(corruptID): res=%+v err=%v", cRes, cErr)
	}
	sameBootReused := Identity{
		PID: visitorID.PID, SessionID: visitorID.SessionID,
		StartTime: visitorID.StartTime + "-reused",
	}
	res, err = stopWithBudgets(
		t.Context(), sameBootReused, time.Second, time.Second, listProcesses,
	)
	if err != nil || res.Matched || !res.Stopped {
		t.Fatalf("stopWithBudgets(sameBootReused): res=%+v err=%v", res, err)
	}
	if alive, err := IsAlive(visitorID); err != nil || !alive {
		t.Fatalf("visitor killed on mismatched StartTime: alive=%v err=%v",
			alive, err)
	}
	// Invalid identities return safely.
	for _, bad := range []Identity{
		{},
		{PID: 1, SessionID: 1, StartTime: "1"},
		{PID: visitorID.PID, SessionID: 0, StartTime: visitorID.StartTime},
	} {
		if alive, err := IsAlive(bad); err != nil || alive {
			t.Errorf("IsAlive(%+v): alive=%v err=%v", bad, alive, err)
		}
		if res, err := Stop(t.Context(), bad); err != nil ||
			res.Matched || !res.Stopped {
			t.Errorf("Stop(%+v): res=%+v err=%v", bad, res, err)
		}
	}

	// 1. Graceful SIGTERM stop.
	graceFifo := makeFifo(t, "grace")
	pGrace, err := StartSession(t.Context(), SessionSpec{
		RunID: "grace-1", Program: os.Args[0],
		Args:      []string{"-test.run=^TestHelperProcess$"},
		Dir:       workspace,
		OutputDir: filepath.Join(t.TempDir(), "out-grace"),
		Env: []string{
			helperEnv + "=graceful",
			"ZK_AI_READY_FILE=" + graceFifo,
			"PATH=" + systemPath,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pGrace.Release(); err != nil {
		t.Fatal(err)
	}
	readFifoLine(t, graceFifo)
	res, err = Stop(t.Context(), pGrace.Identity)
	if err != nil || !res.Matched || !res.Stopped || len(res.Survivors) != 0 {
		t.Fatalf("Stop(grace): res=%+v err=%v", res, err)
	}
	<-pGrace.Done()
	// Stopping again after wrapper and all children exited reports unmatched.
	res, err = Stop(t.Context(), pGrace.Identity)
	if err != nil || res.Matched || !res.Stopped {
		t.Fatalf("Stop(already exited): res=%+v err=%v", res, err)
	}

	// 2. Stubborn SIGTERM-ignoring tree (setpgid child + setsid grandchild).
	treeFifo := makeFifo(t, "tree")
	pTree, err := StartSession(t.Context(), SessionSpec{
		RunID: "tree-1", Program: os.Args[0],
		Args:      []string{"-test.run=^TestHelperProcess$"},
		Dir:       workspace,
		OutputDir: filepath.Join(t.TempDir(), "out-tree"),
		Env: []string{
			helperEnv + "=stubborn-tree",
			"ZK_AI_READY_FILE=" + treeFifo,
			"PATH=" + systemPath,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pTree.Release(); err != nil {
		t.Fatal(err)
	}
	pids := strings.Fields(readFifoLine(t, treeFifo))
	if len(pids) != 3 {
		t.Fatalf("expected 3 pids from stubborn-tree, got %q", pids)
	}
	var childIDs []Identity
	for _, s := range pids {
		pid, err := strconv.Atoi(s)
		if err != nil {
			t.Fatal(err)
		}
		info, alive, err := readProcess(pid)
		if err != nil || !alive {
			t.Fatalf("child %d not alive: alive=%v err=%v", pid, alive, err)
		}
		childIDs = append(childIDs, Identity{
			PID: info.PID, SessionID: info.SID, StartTime: info.StartTime,
		})
	}

	// First check cancelled context reports survivors without hanging.
	cancelCtx, cancelNow := context.WithCancel(t.Context())
	cancelNow()
	canceledRes, cancelErr := stopWithBudgets(
		cancelCtx, pTree.Identity, time.Second, time.Second, listProcesses,
	)
	if cancelErr == nil || !canceledRes.Matched || canceledRes.Stopped ||
		len(canceledRes.Survivors) == 0 {
		t.Fatalf("canceled stop: res=%+v err=%v", canceledRes, cancelErr)
	}

	// Escalate SIGTERM (150ms grace) -> SIGKILL (5s killWait): all 4
	// processes (wrapper + stubborn-tree + setpgid child + setsid grandchild)
	// must exit, while visitor in workspace stays alive.
	res, err = stopWithBudgets(
		t.Context(), pTree.Identity, 150*time.Millisecond, 5*time.Second,
		listProcesses,
	)
	if err != nil || !res.Matched || !res.Stopped || len(res.Survivors) != 0 {
		t.Fatalf("stopWithBudgets(tree): res=%+v err=%v", res, err)
	}
	<-pTree.Done()
	for _, cid := range childIDs {
		if alive, err := IsAlive(cid); err != nil || alive {
			t.Errorf("descendant %+v survived stop: alive=%v err=%v",
				cid, alive, err)
		}
	}

	// 3. Process that spawns a new setsid child AFTER SIGTERM arrives:
	// waitExit must discover, signal, and kill it cleanly.
	lateFifo := makeFifo(t, "late-ready")
	neverFifo := makeFifo(t, "never")
	neverHold, err := os.OpenFile(neverFifo, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = neverHold.Close() })
	pLate, err := StartSession(t.Context(), SessionSpec{
		RunID: "late-1", Program: os.Args[0],
		Args:      []string{"-test.run=^TestHelperProcess$"},
		Dir:       workspace,
		OutputDir: filepath.Join(t.TempDir(), "out-late"),
		Env: []string{
			helperEnv + "=late-child",
			"ZK_AI_READY_FILE=" + lateFifo,
			"ZK_AI_NEVER_FIFO=" + neverFifo,
			"PATH=" + systemPath,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pLate.Release(); err != nil {
		t.Fatal(err)
	}
	readFifoLine(t, lateFifo)
	res, err = stopWithBudgets(
		t.Context(), pLate.Identity, 300*time.Millisecond, 5*time.Second,
		listProcesses,
	)
	if err != nil || !res.Matched || !res.Stopped || len(res.Survivors) != 0 {
		t.Fatalf("stopWithBudgets(late): res=%+v err=%v", res, err)
	}
	<-pLate.Done()

	if alive, err := IsAlive(visitorID); err != nil || !alive {
		t.Fatalf("unrelated visitor in workspace died: alive=%v err=%v",
			alive, err)
	}
}

// TestStopAfterWrapperExitsAndRetry checks both lingering same-session
// background children after the wrapper exits 0 and retrying Stop after a
// cancelled stop leaves a SIGTERM-ignoring child behind.
func TestStopAfterWrapperExitsAndRetry(t *testing.T) {
	workspace := t.TempDir()

	// (a) Program exits 0 while leaving a background child in the same session.
	bgFifo := makeFifo(t, "bg-child")
	pBg, err := StartSession(t.Context(), SessionSpec{
		RunID: "bg-1", Program: os.Args[0],
		Args:      []string{"-test.run=^TestHelperProcess$"},
		Dir:       workspace,
		OutputDir: filepath.Join(t.TempDir(), "out-bg"),
		Env: []string{
			helperEnv + "=exits-leaving-child",
			"ZK_AI_READY_FILE=" + bgFifo,
			"PATH=" + systemPath,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pBg.Release(); err != nil {
		t.Fatal(err)
	}
	bgPID, err := strconv.Atoi(readFifoLine(t, bgFifo))
	if err != nil {
		t.Fatal(err)
	}
	<-pBg.Done()
	bgInfo, alive, err := readProcess(bgPID)
	if err != nil || !alive || bgInfo.SID != pBg.Identity.SessionID {
		t.Fatalf("bg child not in session: info=%+v alive=%v err=%v",
			bgInfo, alive, err)
	}
	bgID := Identity{bgInfo.PID, bgInfo.SID, bgInfo.StartTime}
	if wAlive, err := IsAlive(pBg.Identity); err != nil || wAlive {
		t.Fatalf("wrapper still alive after Done: alive=%v err=%v", wAlive, err)
	}
	res, err := Stop(t.Context(), pBg.Identity)
	if err != nil || !res.Matched || !res.Stopped || len(res.Survivors) != 0 {
		t.Fatalf("Stop(bg orphan): res=%+v err=%v", res, err)
	}
	if alive, err := IsAlive(bgID); err != nil || alive {
		t.Fatalf("background child survived Stop: alive=%v err=%v", alive, err)
	}

	// (b) Wrapper exits while a stubborn child ignores SIGTERM; first Stop is
	// cancelled, then retry Stop finds the child via SessionID and SIGKILLs it.
	stubFifo := makeFifo(t, "stub-orphan")
	pStub, err := StartSession(t.Context(), SessionSpec{
		RunID: "stub-orphan-1", Program: os.Args[0],
		Args:      []string{"-test.run=^TestHelperProcess$"},
		Dir:       workspace,
		OutputDir: filepath.Join(t.TempDir(), "out-stub-orphan"),
		Env: []string{
			helperEnv + "=exits-leaving-stubborn",
			"ZK_AI_READY_FILE=" + stubFifo,
			"PATH=" + systemPath,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pStub.Release(); err != nil {
		t.Fatal(err)
	}
	stubPID, err := strconv.Atoi(readFifoLine(t, stubFifo))
	if err != nil {
		t.Fatal(err)
	}
	<-pStub.Done()
	stubInfo, alive, err := readProcess(stubPID)
	if err != nil || !alive || stubInfo.SID != pStub.Identity.SessionID {
		t.Fatalf("stubborn child not in session: info=%+v alive=%v err=%v",
			stubInfo, alive, err)
	}
	stubID := Identity{stubInfo.PID, stubInfo.SID, stubInfo.StartTime}
	t.Cleanup(func() { _ = unix.Kill(stubID.PID, unix.SIGKILL) })

	cancelCtx, cancelNow := context.WithCancel(t.Context())
	cancelNow()
	firstRes, firstErr := stopWithBudgets(
		cancelCtx, pStub.Identity, time.Second, time.Second, listProcesses,
	)
	if firstErr == nil || !firstRes.Matched || firstRes.Stopped ||
		len(firstRes.Survivors) != 1 || firstRes.Survivors[0].PID != stubID.PID {
		t.Fatalf("first cancelled Stop: res=%+v err=%v", firstRes, firstErr)
	}

	retryRes, retryErr := stopWithBudgets(
		t.Context(), pStub.Identity, 100*time.Millisecond, 5*time.Second,
		listProcesses,
	)
	if retryErr != nil || !retryRes.Matched || !retryRes.Stopped ||
		len(retryRes.Survivors) != 0 {
		t.Fatalf("retry Stop: res=%+v err=%v", retryRes, retryErr)
	}
	if alive, err := IsAlive(stubID); err != nil || alive {
		t.Fatalf("stubborn child survived retry Stop: alive=%v err=%v",
			alive, err)
	}
}

// TestStopListErrorNeverReportsStopped checks that a process-list error during
// initial lookup or stop waiting never returns Stopped=true alongside err!=nil.
func TestStopListErrorNeverReportsStopped(t *testing.T) {
	wantErr := errors.New("proc scan failed")
	id := Identity{PID: 99999991, SessionID: 99999991, StartTime: "1.0"}

	res, err := stopWithBudgets(
		t.Context(), id, time.Second, time.Second,
		func() ([]processInfo, error) { return nil, wantErr },
	)
	if !errors.Is(err, wantErr) || res.Matched || res.Stopped {
		t.Fatalf("initial list err: res=%+v err=%v", res, err)
	}

	calls := 0
	res, err = stopWithBudgets(
		t.Context(), id, time.Second, time.Second,
		func() ([]processInfo, error) {
			calls++
			if calls == 1 {
				return []processInfo{{
					PID: id.PID, PPID: 1, PGID: id.SessionID,
					SID: id.SessionID, StartTime: id.StartTime,
				}}, nil
			}
			return nil, wantErr
		},
	)
	if !errors.Is(err, wantErr) || !res.Matched || res.Stopped {
		t.Fatalf("mid-wait list err: res=%+v err=%v", res, err)
	}

	// When the exact wrapper identity is alive, stopChecked bypasses checkBoot
	// (immune to host boot-time clock steps) and proceeds to list/stop.
	aliveCalls := 0
	bootCalled := false
	res, err = stopChecked(t.Context(), id, time.Second, time.Second, stopHooks{
		isAlive: func(Identity) (bool, error) { return true, nil },
		checkBoot: func(string) (bool, error) {
			bootCalled = true
			return false, nil
		},
		list: func() ([]processInfo, error) { aliveCalls++; return nil, nil },
	})
	if err != nil || bootCalled || aliveCalls != 1 || !res.Stopped {
		t.Fatalf("alive stopChecked: boot=%v list=%d res=%+v err=%v",
			bootCalled, aliveCalls, res, err)
	}
	aliveErr := errors.New("isAlive failed")
	res, err = stopChecked(t.Context(), id, time.Second, time.Second, stopHooks{
		isAlive:   func(Identity) (bool, error) { return false, aliveErr },
		checkBoot: func(string) (bool, error) { bootCalled = true; return true, nil },
		list:      func() ([]processInfo, error) { return nil, nil },
	})
	if !errors.Is(err, aliveErr) || bootCalled || res.Stopped {
		t.Fatalf("aliveErr stopChecked: boot=%v res=%+v err=%v",
			bootCalled, res, err)
	}

	// Pre-boot start time (when wrapper is not live) skips process scan
	// completely; boot check error returns Stopped=false and err.
	called := false
	notAlive := func(Identity) (bool, error) { return false, nil }
	res, err = stopChecked(t.Context(), id, time.Second, time.Second, stopHooks{
		isAlive:   notAlive,
		checkBoot: func(string) (bool, error) { return false, nil },
		list:      func() ([]processInfo, error) { called = true; return nil, nil },
	})
	if err != nil || called || res.Matched || !res.Stopped {
		t.Fatalf("pre-boot stopChecked: called=%v res=%+v err=%v",
			called, res, err)
	}
	bootErr := errors.New("boot read failed")
	res, err = stopChecked(t.Context(), id, time.Second, time.Second, stopHooks{
		isAlive:   notAlive,
		checkBoot: func(string) (bool, error) { return false, bootErr },
		list:      func() ([]processInfo, error) { called = true; return nil, nil },
	})
	if !errors.Is(err, bootErr) || called || res.Stopped {
		t.Fatalf("boot error stopChecked: called=%v res=%+v err=%v",
			called, res, err)
	}
	if res, err := stopWithBudgets(
		t.Context(), Identity{}, time.Second, time.Second, listProcesses,
	); err != nil || !res.Stopped {
		t.Fatalf("empty stopWithBudgets: res=%+v err=%v", res, err)
	}
}

// TestOwnedSetEdgeCases covers mid-stop PID reuse, late descendant discovery,
// and refusing to group-signal a PGID shared with an unowned process.
func TestOwnedSetEdgeCases(t *testing.T) {
	o := &ownedSet{
		pids:     map[int]string{100: "t1", 101: "t2"},
		sessions: map[int]bool{100: true, 101: true},
	}
	// PID 101 was reused with a new start time "t2-reused", while PID 100
	// spawned a new child PID 102 in its own session (SID 102) and grandchild
	// PID 103 in SID 102, and PID 200 shares PGID 100 as an unowned process.
	procs := []processInfo{
		{PID: 100, PPID: 1, PGID: 100, SID: 100, StartTime: "t1"},
		{PID: 101, PPID: 1, PGID: 101, SID: 101, StartTime: "t2-reused"},
		{PID: 102, PPID: 100, PGID: 102, SID: 102, StartTime: "t3"},
		{PID: 103, PPID: 1, PGID: 103, SID: 102, StartTime: "t4"},
		{PID: 200, PPID: 1, PGID: 100, SID: 200, StartTime: "t5"},
	}
	survivors, added := o.refresh(procs)
	if !added || len(survivors) != 3 {
		t.Fatalf("expected 3 survivors (added=true), got added=%v %+v",
			added, survivors)
	}
	if o.pids[101] != "" || o.sessions[101] || o.pids[200] != "" {
		t.Errorf("reused or unowned PID tracked: pids=%+v sessions=%+v",
			o.pids, o.sessions)
	}
	// signal with invalid signal (-1) hits EINVAL safely without killing.
	self, ok, err := readProcess(os.Getpid())
	if err != nil || !ok {
		t.Fatalf("readProcess(self): ok=%v err=%v", ok, err)
	}
	oSelf := &ownedSet{
		pids:     map[int]string{self.PID: self.StartTime},
		sessions: map[int]bool{self.SID: true},
	}
	oSelf.signal([]processInfo{self}, []processInfo{self}, unix.Signal(-1))
	o.signal(survivors, procs, 0)
}
