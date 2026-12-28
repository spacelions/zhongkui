package agy

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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

func validInvocation(t *testing.T, program string) Invocation {
	t.Helper()
	base := t.TempDir()
	workspace := filepath.Join(base, "workspace")
	tmpDir := filepath.Join(base, "tmp")
	home := filepath.Join(base, "home")
	for _, d := range []string{workspace, tmpDir, home} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return Invocation{
		Program:       program,
		Model:         "gemini-4-neon-xhigh",
		Workspace:     workspace,
		SettingsFile:  filepath.Join(base, "settings.json"),
		SchemaFile:    filepath.Join(base, "schema.json"),
		Prompt:        "Review pull request #140",
		Home:          home,
		TmpDir:        tmpDir,
		ExtraPathDirs: []string{filepath.Dir(program), "/opt/extra/bin"},
	}
}

func TestFindProgram(t *testing.T) {
	prog := makeFakeAgy(t, "#!/bin/sh\nexit 0\n")
	t.Setenv("PATH", filepath.Dir(prog))
	got, err := FindProgram()
	if err != nil || got != prog || !filepath.IsAbs(got) {
		t.Fatalf("FindProgram = %q, %v; want %q", got, err, prog)
	}

	// Missing binary on PATH returns error.
	t.Setenv("PATH", t.TempDir())
	if _, err := FindProgram(); err == nil {
		t.Error("FindProgram succeeded with empty PATH dir")
	}

	// Relative PATH entry is rejected (exec.ErrDot) and never wraps nil.
	t.Chdir(filepath.Dir(prog))
	t.Setenv("PATH", ".")
	if _, err := FindProgram(); err == nil {
		t.Error("FindProgram succeeded with relative PATH")
	}
}

func TestInvocationValidate(t *testing.T) {
	prog := makeFakeAgy(t, "#!/bin/sh\nexit 0\n")
	if err := validInvocation(t, prog).Validate(); err != nil {
		t.Fatalf("valid invocation rejected: %v", err)
	}

	nonExec := filepath.Join(t.TempDir(), "not-exec")
	if err := os.WriteFile(nonExec, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing-agy")

	cases := map[string]func(*Invocation){
		"relative program":   func(i *Invocation) { i.Program = "agy" },
		"relative workspace": func(i *Invocation) { i.Workspace = "ws" },
		"relative settings":  func(i *Invocation) { i.SettingsFile = "s.json" },
		"relative schema":    func(i *Invocation) { i.SchemaFile = "sc.json" },
		"relative home":      func(i *Invocation) { i.Home = "home" },
		"relative tmpdir":    func(i *Invocation) { i.TmpDir = "tmp" },
		"newline home":       func(i *Invocation) { i.Home = "/tmp/h\n" },
		"relative extra dir": func(i *Invocation) {
			i.ExtraPathDirs = []string{"rel/bin"}
		},
		"empty model":   func(i *Invocation) { i.Model = "   " },
		"empty prompt":  func(i *Invocation) { i.Prompt = "\n\t" },
		"missing bin":   func(i *Invocation) { i.Program = missing },
		"non-exec bin":  func(i *Invocation) { i.Program = nonExec },
		"dir as binary": func(i *Invocation) { i.Program = t.TempDir() },
	}
	for name, mutate := range cases {
		inv := validInvocation(t, prog)
		mutate(&inv)
		if err := inv.Validate(); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}

// TestStartIsolatesEnvAndCapturesStreams checks that Start passes exact agy
// flags, runs in workspace/, captures stdout and stderr separately, writes an
// atomic private ended record, and leaks ZERO GITHUB_TOKEN, LINEAR_API_KEY,
// GIT_* variables, or other host secrets into the child environment.
func TestStartIsolatesEnvAndCapturesStreams(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "ghp_super_secret_token")
	t.Setenv("GH_TOKEN", "gho_super_secret_token")
	t.Setenv("LINEAR_API_KEY", "lin_api_super_secret_key")
	t.Setenv("GIT_DIR", "/must/not/leak/git")
	t.Setenv("GIT_WORK_TREE", "/must/not/leak/tree")
	t.Setenv("UNRELATED_HOST_VAR", "must_not_leak")

	captureDir := t.TempDir()
	script := `#!/bin/sh
pwd > "` + captureDir + `/pwd.txt"
env > "` + captureDir + `/env.txt"
: > "` + captureDir + `/args.txt"
for a in "$@"; do printf '%s\n' "$a" >> "` + captureDir + `/args.txt"; done
printf 'diagnostic on stderr\n' >&2
printf '{"conversation_id":"conv-123","status":"SUCCESS",'
printf '"response":"ok","structured_output":{"form":"zk review","version":1}}\n'
`
	prog := makeFakeAgy(t, script)
	inv := validInvocation(t, prog)
	outputDir := filepath.Join(t.TempDir(), "logs", "run-42")

	pending, err := Start(t.Context(), inv, "run-42", outputDir)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if pending.Identity.PID <= 1 ||
		pending.Identity.SessionID != pending.Identity.PID ||
		pending.Identity.StartTime == "" {
		t.Fatalf("unexpected identity: %+v", pending.Identity)
	}

	// Before Release: process is alive, ended does not exist, fake agy did not
	// run yet.
	if alive, err := IsAlive(pending.Identity); err != nil || !alive {
		t.Fatalf("before release IsAlive: alive=%v err=%v", alive, err)
	}
	if _, ok, err := ReadEnded(outputDir, "run-42"); err != nil || ok {
		t.Fatalf("ended before release: ok=%v err=%v", ok, err)
	}
	if _, err := os.Stat(filepath.Join(captureDir, "env.txt")); !os.IsNotExist(
		err,
	) {
		t.Fatalf("program ran before Release: %v", err)
	}

	beforeRelease := time.Now().UTC().Add(-2 * time.Second)
	if err := pending.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	select {
	case <-pending.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("wrapper did not finish after Release")
	}
	if err := pending.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}

	// Verify ended record.
	ended, ok, err := ReadEnded(outputDir, "run-42")
	if err != nil || !ok {
		t.Fatalf("ReadEnded: ok=%v err=%v", ok, err)
	}
	if ended.RunID != "run-42" || ended.ExitCode != 0 ||
		ended.EndedAt.Before(beforeRelease) {
		t.Errorf("unexpected ended record: %+v", ended)
	}

	// Verify decoded JSON output and separate stderr file.
	out, err := ReadOutput(outputDir)
	if err != nil {
		t.Fatalf("ReadOutput: %v", err)
	}
	if !out.Succeeded() || out.ConversationID != "conv-123" ||
		string(out.StructuredOutput) != `{"form":"zk review","version":1}` {
		t.Errorf("unexpected output: %+v", out)
	}
	stderrData, err := os.ReadFile(filepath.Join(outputDir, ErrFile))
	if err != nil ||
		strings.TrimSpace(string(stderrData)) != "diagnostic on stderr" {
		t.Errorf("stderr file: %q err=%v", stderrData, err)
	}

	// Verify file permissions are private (0600).
	for _, name := range []string{OutFile, ErrFile, EndedFile} {
		info, err := os.Stat(filepath.Join(outputDir, name))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode: %v err=%v", name, info, err)
		}
	}

	// Verify working directory, exact flags, and isolated minimal environment.
	pwdBytes, err := os.ReadFile(filepath.Join(captureDir, "pwd.txt"))
	if err != nil {
		t.Fatal(err)
	}
	wantWS, _ := filepath.EvalSymlinks(inv.Workspace)
	gotWS, _ := filepath.EvalSymlinks(strings.TrimSpace(string(pwdBytes)))
	if gotWS != wantWS {
		t.Errorf("pwd = %q, want %q", gotWS, wantWS)
	}
	argsBytes, err := os.ReadFile(filepath.Join(captureDir, "args.txt"))
	if err != nil {
		t.Fatal(err)
	}
	gotArgs := strings.Split(strings.TrimSuffix(string(argsBytes), "\n"), "\n")
	if !slices.Equal(gotArgs, inv.Args()) {
		t.Errorf("args:\ngot  %q\nwant %q", gotArgs, inv.Args())
	}
	envBytes, err := os.ReadFile(filepath.Join(captureDir, "env.txt"))
	if err != nil {
		t.Fatal(err)
	}
	envText := string(envBytes)
	for _, forbidden := range []string{
		"GITHUB_TOKEN", "GH_TOKEN", "LINEAR_API_KEY", "UNRELATED_HOST_VAR",
		"GIT_DIR", "GIT_WORK_TREE",
		"ghp_super_secret_token", "lin_api_super_secret_key",
	} {
		if strings.Contains(envText, forbidden) {
			t.Errorf("secret/host var %q leaked into child env:\n%s",
				forbidden, envText)
		}
	}
	for _, required := range []string{
		"HOME=" + inv.Home,
		"TMPDIR=" + inv.TmpDir,
		"PATH=" + filepath.Dir(prog) + ":/opt/extra/bin:" + systemPath,
	} {
		if !strings.Contains(envText, required) {
			t.Errorf("missing %q in child env:\n%s", required, envText)
		}
	}

	// Calling Start with invalid Invocation returns error without launching.
	badInv := inv
	badInv.Model = ""
	if _, err := Start(t.Context(), badInv, "run-bad", t.TempDir()); err == nil {
		t.Error("Start accepted empty model")
	}
	wantBrain := filepath.Join(inv.Home, ".gemini", "antigravity-cli", "brain")
	if got := BrainDir(inv.Home); got != wantBrain {
		t.Errorf("BrainDir = %q, want %q", got, wantBrain)
	}
}

func TestDecodeOutputAndReadEndedErrors(t *testing.T) {
	// Structured output null becomes nil; vendor error sets Succeeded() false.
	out, err := DecodeOutput([]byte(
		`{"conversation_id":"c1","status":"ERROR","error":"quota",` +
			`"structured_output":null}`,
	))
	if err != nil || out.Succeeded() || out.StructuredOutput != nil ||
		out.Error != "quota" || out.ConversationID != "c1" {
		t.Fatalf("unexpected error envelope: %+v err=%v", out, err)
	}

	for name, data := range map[string][]byte{
		"empty":     []byte("   "),
		"oversized": make([]byte, maxOutputBytes+1),
		"array":     []byte("[]"),
		"null":      []byte("null"),
		"bad json":  []byte("{broken"),
		"trailing":  []byte(`{"status":"SUCCESS"}{}`),
	} {
		if _, err := DecodeOutput(data); err == nil {
			t.Errorf("DecodeOutput(%s): expected error", name)
		}
	}

	if _, err := ReadOutput(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("ReadOutput on missing dir succeeded")
	}
	if _, err := ReadOutput(t.TempDir()); err == nil {
		t.Error("ReadOutput on missing file succeeded")
	}

	// ReadEnded error cases: missing dir behaves as absent; regular file as
	// outputDir returns ENOTDIR error.
	missingDir := filepath.Join(t.TempDir(), "nope")
	if _, ok, err := ReadEnded(missingDir, "r1"); err != nil || ok {
		t.Errorf("ReadEnded missing dir: ok=%v err=%v", ok, err)
	}
	notDir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := ReadEnded(notDir, "r1"); err == nil || ok {
		t.Errorf("ReadEnded file as dir: ok=%v err=%v", ok, err)
	}
	const validEnd = `"ended_at":"2026-12-27T00:00:00Z"`
	for name, content := range map[string]string{
		"oversized":     strings.Repeat("x", maxEndedBytes+1),
		"bad json":      "{bad",
		"unknown field": `{"run_id":"r1","exit_code":0,` + validEnd + `,"x":1}`,
		"trailing":      `{"run_id":"r1","exit_code":0,` + validEnd + `}{}`,
		"wrong run id":  `{"run_id":"other","exit_code":0,` + validEnd + `}`,
		"zero ended_at": `{"run_id":"r1","exit_code":0}`,
	} {
		dir := t.TempDir()
		if err := os.WriteFile(
			filepath.Join(dir, EndedFile), []byte(content), 0o600,
		); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := ReadEnded(dir, "r1"); err == nil || !ok {
			t.Errorf("ReadEnded(%s): ok=%v err=%v", name, ok, err)
		}
	}
}
