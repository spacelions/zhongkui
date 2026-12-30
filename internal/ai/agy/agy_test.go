package agy

import (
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

func validInvocation(t *testing.T, program string) ai.Invocation {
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
	return ai.Invocation{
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

func TestFindProgramAndName(t *testing.T) {
	client := New()
	if client.Name() != VendorName {
		t.Fatalf("Name = %q, want %q", client.Name(), VendorName)
	}
	prog := makeFakeAgy(t, "#!/bin/sh\nexit 0\n")
	t.Setenv("PATH", filepath.Dir(prog))
	got, err := client.FindProgram()
	if err != nil || got != prog || !filepath.IsAbs(got) {
		t.Fatalf("FindProgram = %q, %v; want %q", got, err, prog)
	}

	// Missing binary on PATH returns error.
	t.Setenv("PATH", t.TempDir())
	if _, err := client.FindProgram(); err == nil {
		t.Error("FindProgram succeeded with empty PATH dir")
	}

	// Relative PATH entry is rejected (exec.ErrDot) and never wraps nil.
	t.Chdir(filepath.Dir(prog))
	t.Setenv("PATH", ".")
	if _, err := client.FindProgram(); err == nil {
		t.Error("FindProgram succeeded with relative PATH")
	}
}

func TestInvocationValidate(t *testing.T) {
	prog := makeFakeAgy(t, "#!/bin/sh\nexit 0\n")
	if err := ValidateInvocation(validInvocation(t, prog)); err != nil {
		t.Fatalf("valid invocation rejected: %v", err)
	}

	nonExec := filepath.Join(t.TempDir(), "not-exec")
	if err := os.WriteFile(nonExec, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing-agy")

	cases := map[string]func(*ai.Invocation){
		"relative program":   func(i *ai.Invocation) { i.Program = "agy" },
		"relative workspace": func(i *ai.Invocation) { i.Workspace = "ws" },
		"relative settings":  func(i *ai.Invocation) { i.SettingsFile = "s.json" },
		"relative schema":    func(i *ai.Invocation) { i.SchemaFile = "sc.json" },
		"relative home":      func(i *ai.Invocation) { i.Home = "home" },
		"relative tmpdir":    func(i *ai.Invocation) { i.TmpDir = "tmp" },
		"newline home":       func(i *ai.Invocation) { i.Home = "/tmp/h\n" },
		"relative extra dir": func(i *ai.Invocation) {
			i.ExtraPathDirs = []string{"rel/bin"}
		},
		"empty model":   func(i *ai.Invocation) { i.Model = "   " },
		"empty prompt":  func(i *ai.Invocation) { i.Prompt = "\n\t" },
		"missing bin":   func(i *ai.Invocation) { i.Program = missing },
		"non-exec bin":  func(i *ai.Invocation) { i.Program = nonExec },
		"dir as binary": func(i *ai.Invocation) { i.Program = t.TempDir() },
	}
	for name, mutate := range cases {
		inv := validInvocation(t, prog)
		mutate(&inv)
		if err := ValidateInvocation(inv); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}

// TestCommandIsolatesEnvAndArgs checks that Command returns the exact agy
// program, flags and workspace, and an environment of HOME, PATH and TMPDIR
// alone: ZERO GITHUB_TOKEN, LINEAR_API_KEY, GIT_* variables, or other host
// secrets. That a launched program gets exactly this is checked in
// internal/runner.
func TestCommandIsolatesEnvAndArgs(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "ghp_super_secret_token")
	t.Setenv("GH_TOKEN", "gho_super_secret_token")
	t.Setenv("LINEAR_API_KEY", "lin_api_super_secret_key")
	t.Setenv("GIT_DIR", "/must/not/leak/git")
	t.Setenv("GIT_WORK_TREE", "/must/not/leak/tree")
	t.Setenv("UNRELATED_HOST_VAR", "must_not_leak")

	prog := makeFakeAgy(t, "#!/bin/sh\nexit 0\n")
	inv := validInvocation(t, prog)
	client := New()
	cmd, err := client.Command(inv)
	if err != nil {
		t.Fatalf("Command: %v", err)
	}
	if cmd.Program != prog || cmd.Dir != inv.Workspace {
		t.Errorf("program = %q in %q, want %q in %q",
			cmd.Program, cmd.Dir, prog, inv.Workspace)
	}
	wantArgs := []string{
		"--no-server", "--model", inv.Model, "--settings", inv.SettingsFile,
		"--output-format", "json", "--json-schema", inv.SchemaFile,
		"--disable-slash-commands", "--print", inv.Prompt,
	}
	if !slices.Equal(cmd.Args, wantArgs) || !slices.Equal(Args(inv), wantArgs) {
		t.Errorf("args:\ngot  %q\nArgs %q\nwant %q", cmd.Args, Args(inv), wantArgs)
	}

	// The exact list, so that nothing from the host can be in it.
	wantEnv := []string{
		"HOME=" + inv.Home,
		"PATH=" + ai.BuildPath(filepath.Dir(prog), inv.ExtraPathDirs),
		"TMPDIR=" + inv.TmpDir,
	}
	if !slices.Equal(cmd.Env, wantEnv) {
		t.Errorf("env:\ngot  %q\nwant %q", cmd.Env, wantEnv)
	}
	envText := strings.Join(cmd.Env, "\n")
	for _, forbidden := range []string{
		"GITHUB_TOKEN", "GH_TOKEN", "LINEAR_API_KEY", "UNRELATED_HOST_VAR",
		"GIT_DIR", "GIT_WORK_TREE", "ghp_super_secret_token",
		"gho_super_secret_token", "lin_api_super_secret_key", "must_not_leak",
	} {
		if strings.Contains(envText, forbidden) {
			t.Errorf("secret/host var %q leaked into env:\n%s", forbidden, envText)
		}
	}

	// An invalid Invocation returns an error and no command.
	badInv := inv
	badInv.Model = ""
	if bad, err := client.Command(badInv); err == nil || bad.Program != "" {
		t.Errorf("Command(empty model) = %+v, %v", bad, err)
	}
	wantBrain := filepath.Join(inv.Home, ".gemini", "antigravity-cli", "brain")
	if got := client.ConversationOutputRoot(inv.Home); got != wantBrain {
		t.Errorf("ConversationOutputRoot = %q, want %q", got, wantBrain)
	}
	if got := client.ConversationOutputRoot(""); got != "" {
		t.Errorf("ConversationOutputRoot('') = %q, want empty", got)
	}
	if err := client.ValidateInvocation(inv); err != nil {
		t.Errorf("client.ValidateInvocation: %v", err)
	}
}

func TestDecodeOutputAndReadOutputErrors(t *testing.T) {
	client := New()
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
		"oversized": make([]byte, ai.MaxOutputBytes+1),
		"array":     []byte("[]"),
		"null":      []byte("null"),
		"bad json":  []byte("{broken"),
		"trailing":  []byte(`{"status":"SUCCESS"}{}`),
	} {
		if _, err := DecodeOutput(data); err == nil {
			t.Errorf("DecodeOutput(%s): expected error", name)
		}
	}

	// A finished run's output file is read and decoded.
	outputDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outputDir, ai.OutFile), []byte(
		`{"conversation_id":"conv-123","status":"SUCCESS","response":"ok",`+
			`"structured_output":{"form":"zk review","version":1}}`+"\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = client.ReadOutput(outputDir)
	if err != nil || !out.Succeeded() || out.ConversationID != "conv-123" ||
		string(out.StructuredOutput) != `{"form":"zk review","version":1}` {
		t.Errorf("ReadOutput = %+v, %v", out, err)
	}

	missingDir := filepath.Join(t.TempDir(), "missing")
	if _, err := client.ReadOutput(missingDir); err == nil {
		t.Error("ReadOutput on missing dir succeeded")
	}
	if _, err := client.ReadOutput(t.TempDir()); err == nil {
		t.Error("ReadOutput on missing file succeeded")
	}
}
