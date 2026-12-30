package agy

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/ai"
)

func makeFakeAgy(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "agy")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func validAssignment(t *testing.T, progDir string) ai.Assignment {
	t.Helper()
	base := t.TempDir()
	runDir := filepath.Join(base, "run")
	workDir := filepath.Join(runDir, "workspace")
	tmpDir := filepath.Join(runDir, "tmp")
	home := filepath.Join(base, "home")
	for _, d := range []string{workDir, tmpDir, home} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return ai.Assignment{
		Vendor:        VendorName,
		Model:         "gemini-4-neon-xhigh",
		Instructions:  "Review pull request #140",
		RunDir:        runDir,
		WorkDir:       workDir,
		Home:          home,
		TmpDir:        tmpDir,
		ExtraPathDirs: []string{progDir, "/opt/extra/bin"},
		Gate:          []string{"/run/zk", "check-gate", "/run/gate.json"},
		Form:          []byte(`{"type":"object"}`),
	}
}

func TestProgramValidationAndLookup(t *testing.T) {
	client := New()
	if client.Name() != VendorName {
		t.Fatalf("Name = %q, want %q", client.Name(), VendorName)
	}
	prog := makeFakeAgy(t, "#!/bin/sh\nexit 0\n")
	progDir := filepath.Dir(prog)
	t.Setenv("PATH", progDir)

	if _, err := client.Prepare(validAssignment(t, progDir)); err != nil {
		t.Fatalf("valid assignment rejected: %v", err)
	}

	cases := map[string]func(*ai.Assignment){
		"relative runDir":    func(a *ai.Assignment) { a.RunDir = "run" },
		"relative workDir":   func(a *ai.Assignment) { a.WorkDir = "ws" },
		"relative home":      func(a *ai.Assignment) { a.Home = "home" },
		"double slash home":  func(a *ai.Assignment) { a.Home = "//" },
		"dot root home":      func(a *ai.Assignment) { a.Home = "/." },
		"dotdot root home":   func(a *ai.Assignment) { a.Home = "/a/.." },
		"relative tmpDir":    func(a *ai.Assignment) { a.TmpDir = "tmp" },
		"newline home":       func(a *ai.Assignment) { a.Home = "/tmp/h\n" },
		"relative extra dir": func(a *ai.Assignment) { a.ExtraPathDirs = []string{"rel/bin"} },
		"workDir outside":    func(a *ai.Assignment) { a.WorkDir = filepath.Dir(a.RunDir) },
		"workDir sibling":    func(a *ai.Assignment) { a.WorkDir = filepath.Join(filepath.Dir(a.RunDir), "other") },
		"empty model":        func(a *ai.Assignment) { a.Model = "   " },
		"empty instructions": func(a *ai.Assignment) { a.Instructions = "\n\t" },
		"empty form":         func(a *ai.Assignment) { a.Form = []byte("  ") },
		"empty gate":         func(a *ai.Assignment) { a.Gate = nil },
		"relative gate bin":  func(a *ai.Assignment) { a.Gate = []string{"zk", "gate"} },
		"empty gate arg":     func(a *ai.Assignment) { a.Gate = []string{"/zk", ""} },
		"newline gate arg":   func(a *ai.Assignment) { a.Gate = []string{"/zk", "a\nb"} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			a := validAssignment(t, progDir)
			mutate(&a)
			if _, err := client.Prepare(a); err == nil {
				t.Errorf("%s: expected error", name)
			}
		})
	}

	// Missing binary on PATH returns error.
	t.Setenv("PATH", t.TempDir())
	if _, err := client.Prepare(validAssignment(t, progDir)); err == nil {
		t.Error("Prepare succeeded with empty PATH dir")
	}

	// Relative PATH entry is rejected (exec.ErrDot).
	t.Chdir(progDir)
	t.Setenv("PATH", ".")
	if _, err := client.Prepare(validAssignment(t, progDir)); err == nil {
		t.Error("Prepare succeeded with relative PATH")
	}
}

// TestProgramIsolatesEnvArgsAndFiles checks that Program returns the exact agy
// executable, flags, workspace, private files, and an environment of HOME,
// PATH and TMPDIR alone: ZERO GITHUB_TOKEN, LINEAR_API_KEY, GIT_* variables,
// or other host secrets.
func TestProgramIsolatesEnvArgsAndFiles(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "ghp_super_secret_token")
	t.Setenv("GH_TOKEN", "gho_super_secret_token")
	t.Setenv("LINEAR_API_KEY", "lin_api_super_secret_key")
	t.Setenv("GIT_DIR", "/must/not/leak/git")
	t.Setenv("GIT_WORK_TREE", "/must/not/leak/tree")
	t.Setenv("UNRELATED_HOST_VAR", "must_not_leak")

	prog := makeFakeAgy(t, "#!/bin/sh\nexit 0\n")
	progDir := filepath.Dir(prog)
	t.Setenv("PATH", progDir)

	a := validAssignment(t, progDir)
	got, err := New().Prepare(a)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if got.Path != prog || got.Dir != a.WorkDir {
		t.Errorf("path/dir = %q in %q, want %q in %q",
			got.Path, got.Dir, prog, a.WorkDir)
	}
	wantArgs := []string{
		"--no-server", "--model", a.Model,
		"--settings", filepath.Join(a.RunDir, "settings.json"),
		"--output-format", "json",
		"--json-schema", filepath.Join(a.RunDir, "form.json"),
		"--disable-slash-commands", "--print", a.Instructions,
	}
	if !slices.Equal(got.Args, wantArgs) {
		t.Errorf("args:\ngot  %q\nwant %q", got.Args, wantArgs)
	}

	wantEnv := []string{
		"HOME=" + a.Home,
		"PATH=" + ai.BuildPath(progDir, a.ExtraPathDirs),
		"TMPDIR=" + a.TmpDir,
	}
	if !slices.Equal(got.Env, wantEnv) {
		t.Errorf("env:\ngot  %q\nwant %q", got.Env, wantEnv)
	}
	envText := strings.Join(got.Env, "\n")
	for _, forbidden := range []string{
		"GITHUB_TOKEN", "GH_TOKEN", "LINEAR_API_KEY", "UNRELATED_HOST_VAR",
		"GIT_DIR", "GIT_WORK_TREE", "ghp_super_secret_token",
		"gho_super_secret_token", "lin_api_super_secret_key", "must_not_leak",
	} {
		if strings.Contains(envText, forbidden) {
			t.Errorf("secret/host var %q leaked into env:\n%s", forbidden, envText)
		}
	}

	byPath := make(map[string]ai.File, len(got.Files))
	for _, f := range got.Files {
		byPath[f.Path] = f
	}
	wantFiles := map[string]bool{
		"hook.sh":       true,
		"settings.json": false,
		"form.json":     false,
		filepath.Join("workspace", ".agents", "hooks.json"): false,
	}
	if len(byPath) != len(wantFiles) {
		t.Fatalf("got %d files (%v), want %d", len(byPath), got.Files, len(wantFiles))
	}
	for path, wantExec := range wantFiles {
		f, ok := byPath[path]
		if !ok || f.Executable != wantExec || len(f.Data) == 0 {
			t.Errorf("file %q = present:%v exec:%v len:%d",
				path, ok, f.Executable, len(f.Data))
		}
	}
	if !bytes.Equal(byPath["form.json"].Data, a.Form) {
		t.Errorf("form.json = %q, want %q", byPath["form.json"].Data, a.Form)
	}
	wantHookCmd := ai.QuotePOSIX(filepath.Join(a.RunDir, "hook.sh"))
	var settings settingsConfig
	if err := json.Unmarshal(byPath["settings.json"].Data, &settings); err != nil {
		t.Fatalf("settings.json invalid: %v", err)
	}
	var hooks map[string]hookDefinition
	if err := json.Unmarshal(
		byPath[filepath.Join("workspace", ".agents", "hooks.json")].Data, &hooks,
	); err != nil {
		t.Fatalf("hooks.json invalid: %v", err)
	}
	if gotCmd := settings.Hooks["zk-gate"].PreToolUse[0].Hooks[0].Command; gotCmd != wantHookCmd {
		t.Errorf("settings.json hook command = %q, want %q", gotCmd, wantHookCmd)
	}
	if gotCmd := hooks["zk-gate"].PreToolUse[0].Hooks[0].Command; gotCmd != wantHookCmd {
		t.Errorf("hooks.json hook command = %q, want %q", gotCmd, wantHookCmd)
	}
	if !strings.Contains(string(byPath["hook.sh"].Data), "'/run/zk' 'check-gate' '/run/gate.json'") {
		t.Errorf("hook.sh missing handed-in gate command:\n%s", byPath["hook.sh"].Data)
	}
}

func TestReportDecodingAndErrors(t *testing.T) {
	client := New()

	// Error field takes precedence over status; null structured_output -> nil.
	rep, err := decodeReport([]byte(
		`{"conversation_id":"c1","status":"SUCCESS","error":"quota",` +
			`"structured_output":null}`,
	))
	if err != nil || rep.Done || rep.Result != nil ||
		rep.Failure != "AI program error: quota" || rep.Session != "c1" {
		t.Fatalf("unexpected error report: %+v err=%v", rep, err)
	}

	// Non-success status and empty status produce exact sentences.
	rep, err = decodeReport([]byte(`{"conversation_id":"c2","status":"FAILED"}`))
	if err != nil || rep.Done ||
		rep.Failure != `AI program finished with status "FAILED"` {
		t.Fatalf("non-success status report = %+v, err=%v", rep, err)
	}
	rep, err = decodeReport([]byte(`{"conversation_id":"c3"}`))
	if err != nil || rep.Done ||
		rep.Failure != "AI program did not report success" {
		t.Fatalf("empty status report = %+v, err=%v", rep, err)
	}

	for name, data := range map[string][]byte{
		"empty":     []byte("   "),
		"oversized": make([]byte, ai.MaxOutputBytes+1),
		"array":     []byte("[]"),
		"null":      []byte("null"),
		"bad json":  []byte("{broken"),
		"trailing":  []byte(`{"status":"SUCCESS"}{}`),
	} {
		if _, err := decodeReport(data); err == nil {
			t.Errorf("decodeReport(%s): expected error", name)
		}
	}

	// A finished run's output file is read and translated cleanly.
	outputDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outputDir, "out.json"), []byte(
		`{"conversation_id":"conv-123","status":"SUCCESS","response":"ok",`+
			`"structured_output":{"form":"zk review","version":1}}`+"\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err = client.ReadReport(outputDir, "out.json")
	if err != nil || !rep.Done || rep.Failure != "" ||
		rep.Session != "conv-123" ||
		string(rep.Result) != `{"form":"zk review","version":1}` {
		t.Errorf("ReadReport = %+v, %v", rep, err)
	}

	missingDir := filepath.Join(t.TempDir(), "missing")
	if _, err := client.ReadReport(missingDir, "out.json"); err == nil {
		t.Error("ReadReport on missing dir succeeded")
	}
	if _, err := client.ReadReport(t.TempDir(), "out.json"); err == nil {
		t.Error("ReadReport on missing file succeeded")
	}
}
