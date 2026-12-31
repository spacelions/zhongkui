package runner

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/ai"
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/testutil"
)

func TestIsRunOwnedPath(t *testing.T) {
	home := t.TempDir()
	runDir := filepath.Join(RunsRoot(home), "run-abc")
	for _, good := range []string{
		runDir,
		filepath.Join(runDir, "checkout"),
		filepath.Join(runDir, "material", "pull-request.md"),
	} {
		if !IsRunOwnedPath(home, good) {
			t.Errorf("IsRunOwnedPath(%q) = false, want true", good)
		}
	}
	for _, tc := range []struct{ home, path string }{
		{"rel", runDir},
		{home, "rel"},
		{home, runDir + "/../run-abc"},
		{home, RunsRoot(home)},
		{home, filepath.Dir(RunsRoot(home))},
		{home, filepath.Join(t.TempDir(), "other")},
		{home, filepath.Join(RunsRoot(home), "bad name")},
	} {
		if IsRunOwnedPath(tc.home, tc.path) {
			t.Errorf("IsRunOwnedPath(%q, %q) = true, want false",
				tc.home, tc.path)
		}
	}
}

func TestWorkspaceSetupControlsAndCleanup(t *testing.T) {
	testutil.FakeProgram(t, "sandbox-exec", testutil.FakeSandboxExec)
	testutil.FakeProgram(t, "nix", testutil.FakeNix)
	fakeBin := filepath.Join(t.TempDir(), "fake-ai")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Fake zk prints its arguments line by line so we can prove the written
	// hook invokes the exact handed-in gate command.
	fakeZK := filepath.Join(t.TempDir(), "zk")
	zkSrc := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done\n"
	if err := testutil.WriteProgram(fakeZK, []byte(zkSrc), 0o700); err != nil {
		t.Fatal(err)
	}

	var seen ai.Assignment
	base := fakeAdapter{name: "alpha", program: fakeBin}
	prepare := ai.NewRegistry(fakeAdapter{
		name:    "alpha",
		program: fakeBin,
		progFn: func(a ai.Assignment) (ai.Program, error) {
			seen = a
			return base.Prepare(a)
		},
	}).Prepare

	home := t.TempDir()
	paths, err := SetupWorkspace(home, "run-1")
	if err != nil {
		t.Fatalf("SetupWorkspace: %v", err)
	}
	if err := os.Mkdir(paths.CheckoutDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteMaterialFiles(paths.MaterialDir, map[string][]byte{
		"pull-request.md": []byte("# Pull Request\n"),
	}); err != nil {
		t.Fatalf("WriteMaterialFiles: %v", err)
	}

	spec := form.Spec{
		Form: form.Review, Version: form.Version, Reviewer: "Alpha", Round: 1,
	}
	step, err := PrepareControls(prepare, ControlOptions{
		Home: home, Program: fakeZK, Vendor: "alpha",
		RunID: "run-1", Model: "model-1", Prompt: "Review it",
		Paths: paths, FormSpec: spec, AgentsMD: []byte("# AGENTS\n"),
	})
	if err != nil {
		t.Fatalf("PrepareControls: %v", err)
	}
	if seen.Vendor != "alpha" || seen.Model != "model-1" ||
		seen.Instructions != "Review it" || seen.RunDir != paths.RunDir ||
		seen.WorkDir != paths.WorkspaceDir || seen.Home != home ||
		seen.TmpDir != paths.VendorTmpDir || seen.TmpDir == paths.ScratchDir ||
		!slices.Equal(seen.Gate, []string{paths.ZKPath, "dashboard", "gate", paths.GatePath}) ||
		len(seen.Form) == 0 {
		t.Fatalf("unexpected assignment handed to adapter: %+v", seen)
	}
	if step.program.Path != fakeBin || step.program.Dir != paths.WorkspaceDir ||
		!slices.Contains(step.program.Env, "HOME="+home) {
		t.Fatalf("unexpected prepared program: %+v", step.program)
	}
	for p, wantPerm := range map[string]os.FileMode{
		paths.ZKPath:                                              0o700,
		paths.GatePath:                                            0o600,
		filepath.Join(paths.RunDir, "hook.sh"):                    0o700,
		filepath.Join(paths.RunDir, "config.json"):                0o600,
		filepath.Join(paths.RunDir, "form.json"):                  0o600,
		filepath.Join(paths.WorkspaceDir, "vendor", "hooks.json"): 0o600,
		filepath.Join(paths.WorkspaceDir, "AGENTS.md"):            0o600,
	} {
		info, err := os.Stat(p)
		if err != nil || info.Mode().Perm() != wantPerm {
			t.Errorf("file %s = %v, err=%v; want perm %o", p, info, err, wantPerm)
		}
	}

	// Execute the written hook.sh and compare the exact words handed to zk.
	out, err := exec.CommandContext(
		t.Context(), filepath.Join(paths.RunDir, "hook.sh"),
	).Output()
	if err != nil {
		t.Fatalf("running written hook.sh: %v", err)
	}
	gotArgs := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	wantArgs := []string{"dashboard", "gate", paths.GatePath}
	if !slices.Equal(gotArgs, wantArgs) {
		t.Errorf("hook called zk with %q, want %q", gotArgs, wantArgs)
	}

	// ListRunDirs returns real directories and ignores files/symlinks.
	if err := os.WriteFile(
		filepath.Join(RunsRoot(home), "stray-file"), []byte("x"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	dirs, err := ListRunDirs(home)
	if err != nil || !slices.Equal(dirs, []string{"run-1"}) {
		t.Fatalf("ListRunDirs = %v, %v", dirs, err)
	}

	// Write a private log inside OutputDir to prove CleanRunDir preserves logs.
	logFile := filepath.Join(paths.OutputDir, "err.txt")
	if err := os.WriteFile(logFile, []byte("kept\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CleanRunDir(home, paths.RunDir); err != nil {
		t.Fatalf("CleanRunDir: %v", err)
	}
	if _, err := os.Lstat(paths.RunDir); !os.IsNotExist(err) {
		t.Errorf("run dir still exists: %v", err)
	}
	if _, err := os.Stat(logFile); err != nil {
		t.Errorf("CleanRunDir removed log file: %v", err)
	}
	// Idempotent when already absent.
	if err := CleanRunDir(home, paths.RunDir); err != nil {
		t.Errorf("second CleanRunDir: %v", err)
	}
}

func TestWorkspaceErrorPaths(t *testing.T) {
	testutil.FakeProgram(t, "sandbox-exec", testutil.FakeSandboxExec)
	testutil.FakeProgram(t, "nix", testutil.FakeNix)
	fakeBin := filepath.Join(t.TempDir(), "fake-ai")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	fakeZK := filepath.Join(t.TempDir(), "zk")
	if err := os.WriteFile(fakeZK, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	fa := fakeAdapter{name: "alpha", program: fakeBin}
	prepare := ai.NewRegistry(fa).Prepare

	// SetupWorkspace validation and open/mkdir failures.
	if _, err := SetupWorkspace("rel", "run-1"); err == nil {
		t.Error("relative home succeeded")
	}
	if _, err := SetupWorkspace(t.TempDir(), "../escape"); err == nil {
		t.Error("bad run ID succeeded")
	}
	missingHome := filepath.Join(t.TempDir(), "missing")
	if _, err := SetupWorkspace(missingHome, "run-1"); err == nil {
		t.Error("missing home succeeded")
	}
	blockedHome := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(blockedHome, "Library"), []byte("file"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := SetupWorkspace(blockedHome, "run-1"); err == nil {
		t.Error("MkdirAll under file succeeded")
	}

	// WriteMaterialFiles error cases: missing dir and symlink target.
	if err := WriteMaterialFiles(
		filepath.Join(t.TempDir(), "nope"), map[string][]byte{"a": []byte("x")},
	); err == nil {
		t.Error("WriteMaterialFiles missing dir succeeded")
	}
	matDir := t.TempDir()
	if err := os.Symlink(
		filepath.Join(t.TempDir(), "outside"), filepath.Join(matDir, "escape.md"),
	); err != nil {
		t.Fatal(err)
	}
	if err := WriteMaterialFiles(matDir, map[string][]byte{
		"escape.md": []byte("x"),
	}); err == nil {
		t.Error("WriteMaterialFiles followed symlink")
	}

	// PrepareControls failure branches.
	home := t.TempDir()
	paths, err := SetupWorkspace(home, "run-err")
	if err != nil {
		t.Fatal(err)
	}
	// Nil prepare function and unknown vendor fail with ai.ErrVendor before touching RunDir.
	if _, err := PrepareControls(nil, ControlOptions{
		Vendor: "alpha",
	}); !errors.Is(err, ai.ErrVendor) {
		t.Errorf("PrepareControls(nil) = %v, want ErrVendor", err)
	}
	if _, err := PrepareControls(prepare, ControlOptions{
		Vendor: "beta",
	}); !errors.Is(err, ai.ErrVendor) {
		t.Errorf("PrepareControls(beta) = %v, want ErrVendor", err)
	}
	validSpec := form.Spec{
		Form: form.Review, Version: form.Version, Reviewer: "Alpha", Round: 1,
	}
	if _, err := PrepareControls(prepare, ControlOptions{
		Vendor: "beta", Paths: paths, FormSpec: validSpec,
	}); !errors.Is(err, ai.ErrVendor) {
		t.Errorf("PrepareControls(beta+paths) = %v, want ErrVendor", err)
	}
	for _, untouched := range []string{"try.sb", "try.sh", "zk", "gate.json"} {
		if _, err := os.Lstat(filepath.Join(paths.RunDir, untouched)); !os.IsNotExist(err) {
			t.Errorf("unknown vendor left %s behind: %v", untouched, err)
		}
	}
	if _, err := Launch(
		t.Context(), PreparedStep{}, "r", t.TempDir(),
	); err == nil {
		t.Error("Launch(empty) succeeded")
	}
	// Colliding adapter file fails before touching RunDir.
	clashPrep := ai.NewRegistry(fakeAdapter{
		name: "alpha",
		progFn: func(ai.Assignment) (ai.Program, error) {
			return ai.Program{
				Path:  fakeBin,
				Files: []ai.File{{Path: "gate.json", Data: []byte("{}")}},
			}, nil
		},
	}).Prepare
	if _, err := PrepareControls(clashPrep, ControlOptions{
		Home: home, Program: fakeZK, Vendor: "alpha",
		RunID: "run-err", Model: "m", Prompt: "p", Paths: paths,
		FormSpec: validSpec,
	}); err == nil || !strings.Contains(err.Error(), "collides") {
		t.Errorf("PrepareControls(colliding file) = %v", err)
	}
	for _, bad := range []string{
		"zk", "gate.json", "result.json", "try.sb", "try.sh",
		filepath.Join("workspace", "AGENTS.md"),
		"checkout/a", "material/a", "tmp/a", "../escape", "/abs",
	} {
		if err := checkVendorFiles([]ai.File{{Path: bad}}); err == nil {
			t.Errorf("checkVendorFiles(%q) unexpectedly succeeded", bad)
		}
	}
	// Missing checkout dir fails sandbox.Prepare.
	if _, err := PrepareControls(prepare, ControlOptions{
		Home: home, Program: fakeZK, Vendor: "alpha",
		RunID: "run-err", Model: "m", Prompt: "p", Paths: paths,
		FormSpec: validSpec,
	}); err == nil {
		t.Error("PrepareControls without checkout succeeded")
	}
	if err := os.Mkdir(paths.CheckoutDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Bad program path fails copyExecutable.
	if _, err := PrepareControls(prepare, ControlOptions{
		Home: home, Program: "rel/zk", Vendor: "alpha",
		RunID: "run-err", Model: "m", Prompt: "p", Paths: paths,
		FormSpec: validSpec,
	}); err == nil {
		t.Error("PrepareControls relative zk succeeded")
	}
	// Invalid form spec fails form.Schema.
	if _, err := PrepareControls(prepare, ControlOptions{
		Home: home, Program: fakeZK, Vendor: "alpha",
		RunID: "run-err", Model: "m", Prompt: "p", Paths: paths,
		FormSpec: form.Spec{Form: "unknown", Version: 99},
	}); err == nil {
		t.Error("PrepareControls invalid schema succeeded")
	}
	// Invalid gate policy (bad Home) fails validateGatePolicy.
	if _, err := PrepareControls(prepare, ControlOptions{
		Home: "rel/home", Program: fakeZK, Vendor: "alpha",
		RunID: "run-err", Model: "m", Prompt: "p", Paths: paths,
		FormSpec: validSpec,
	}); err == nil {
		t.Error("PrepareControls invalid gate policy succeeded")
	}
	// Failing Prepare propagates cleanly.
	badPrep := ai.NewRegistry(fakeAdapter{
		name: "alpha", program: fakeBin, progErr: errors.New("bad program"),
	}).Prepare
	if _, err := PrepareControls(badPrep, ControlOptions{
		Home: home, Program: fakeZK, Vendor: "alpha",
		RunID: "run-err", Model: "m", Prompt: "p", Paths: paths,
		FormSpec: validSpec,
	}); err == nil {
		t.Error("PrepareControls failing Prepare succeeded")
	}
	// Symlink at gate.json fails writeRunFiles.
	if err := os.Remove(paths.GatePath); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Symlink(
		filepath.Join(t.TempDir(), "x"), paths.GatePath,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareControls(prepare, ControlOptions{
		Home: home, Program: fakeZK, Vendor: "alpha",
		RunID: "run-err", Model: "m", Prompt: "p", Paths: paths,
		FormSpec: validSpec,
	}); err == nil || !strings.Contains(err.Error(), "writing gate.json") {
		t.Errorf("PrepareControls symlink gate.json = %v", err)
	}

	// writeRunFiles edge cases: missing dir, invalid paths, blocked parent dir,
	// read-only dir.
	if err := writeRunFiles(
		filepath.Join(t.TempDir(), "nope"), []ai.File{{Path: "a", Data: nil}},
	); err == nil {
		t.Error("writeRunFiles missing dir succeeded")
	}
	runTmp := t.TempDir()
	for _, bad := range []string{
		"", "  ", ".", "..", "../escape", "/abs/path", "sub/../../escape", "a\nb",
	} {
		if err := writeRunFiles(runTmp, []ai.File{{Path: bad}}); err == nil {
			t.Errorf("writeRunFiles(%q) unexpectedly succeeded", bad)
		}
	}
	if err := os.WriteFile(filepath.Join(runTmp, "blocked"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeRunFiles(runTmp, []ai.File{{Path: "blocked/file"}}); err == nil {
		t.Error("writeRunFiles MkdirAll under file succeeded")
	}

	// copyExecutable & writeStreamToRoot error branches.
	if err := copyExecutable(
		filepath.Join(t.TempDir(), "missing-zk"), paths.RunDir,
	); err == nil {
		t.Error("copyExecutable missing src succeeded")
	}
	unreadableZK := filepath.Join(t.TempDir(), "locked-zk")
	if err := os.WriteFile(unreadableZK, []byte("x"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadableZK, 0o600) })
	if err := copyExecutable(unreadableZK, paths.RunDir); err == nil {
		t.Error("copyExecutable unreadable src succeeded")
	}
	if err := writeStreamToRoot(
		filepath.Join(t.TempDir(), "nope"), "zk", bytes.NewReader(nil), 0o700,
	); err == nil {
		t.Error("writeStreamToRoot missing dir succeeded")
	}
	roDir := t.TempDir()
	if err := os.Chmod(roDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0o700) })
	if err := writeStreamToRoot(
		roDir, "zk", bytes.NewReader(nil), 0o700,
	); err == nil {
		t.Error("writeStreamToRoot read-only dir succeeded")
	}
	if err := writeRunFiles(roDir, []ai.File{{Path: "f"}}); err == nil {
		t.Error("writeRunFiles read-only dir succeeded")
	}

	// CleanRunDir & ListRunDirs edge cases.
	freshHome := t.TempDir()
	if dirs, err := ListRunDirs(freshHome); err != nil || len(dirs) != 0 {
		t.Fatalf("ListRunDirs missing = %v, %v", dirs, err)
	}
	if err := CleanRunDir(
		freshHome, filepath.Join(RunsRoot(freshHome), "run-absent"),
	); err != nil {
		t.Fatalf("CleanRunDir missing RunsRoot = %v", err)
	}
	if err := CleanRunDir(freshHome, t.TempDir()); err == nil {
		t.Error("CleanRunDir outside RunsRoot succeeded")
	}
	if err := os.MkdirAll(RunsRoot(freshHome), 0o700); err != nil {
		t.Fatal(err)
	}
	symRun := filepath.Join(RunsRoot(freshHome), "run-sym")
	if err := os.Symlink(t.TempDir(), symRun); err != nil {
		t.Fatal(err)
	}
	if err := CleanRunDir(freshHome, symRun); err == nil {
		t.Error("CleanRunDir followed symlink")
	}

	// Unreadable RunsRoot fails CleanRunDir and ListRunDirs.
	lockedHome := t.TempDir()
	if err := os.MkdirAll(RunsRoot(lockedHome), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(RunsRoot(lockedHome), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(RunsRoot(lockedHome), 0o700) })
	if err := CleanRunDir(
		lockedHome, filepath.Join(RunsRoot(lockedHome), "run-x"),
	); err == nil {
		t.Error("CleanRunDir unreadable RunsRoot succeeded")
	}
	if _, err := ListRunDirs(lockedHome); err == nil {
		t.Error("ListRunDirs unreadable RunsRoot succeeded")
	}
	noReadHome := t.TempDir()
	if err := os.MkdirAll(RunsRoot(noReadHome), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(RunsRoot(noReadHome), 0o100); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(RunsRoot(noReadHome), 0o700) })
	if _, err := ListRunDirs(noReadHome); err == nil {
		t.Error("ListRunDirs execute-only RunsRoot succeeded")
	}
	// readRootFileOptional error branches: absent dir, unreadable dir,
	// non-regular, unreadable file.
	if _, ok, err := readRootFileOptional(
		filepath.Join(t.TempDir(), "absent"), "x", 10,
	); ok || err != nil {
		t.Errorf("readRootFileOptional absent dir = ok:%v err:%v", ok, err)
	}
	if _, _, err := readRootFileOptional(
		RunsRoot(lockedHome), "x", 10,
	); err == nil {
		t.Error("readRootFileOptional unreadable dir succeeded")
	}
	fileDir := t.TempDir()
	lockedFile := filepath.Join(fileDir, "locked")
	if err := os.WriteFile(lockedFile, []byte("x"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(lockedFile, 0o600) })
	if _, _, err := readRootFileOptional(fileDir, "locked", 10); err == nil {
		t.Error("readRootFileOptional unreadable file succeeded")
	}
	noSearch := t.TempDir()
	if err := os.Chmod(noSearch, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(noSearch, 0o700) })
	if _, _, err := readRootFileOptional(noSearch, "a", 10); err == nil {
		t.Error("readRootFileOptional non-searchable dir succeeded")
	}
	symFile := filepath.Join(fileDir, "sym")
	if err := os.Symlink(filepath.Join(t.TempDir(), "x"), symFile); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := readRootFileOptional(fileDir, "sym", 10); !ok ||
		err == nil {
		t.Errorf("readRootFileOptional symlink = ok:%v err:%v", ok, err)
	}
}
