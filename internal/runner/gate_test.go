package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/spacelions/zhongkui/internal/ai"
	"github.com/spacelions/zhongkui/internal/check/form"
)

type fakeVendor struct {
	name        string
	program     string
	findErr     error
	convRoot    func(home string) string
	renderErr   error
	validateErr error
	buildErr    error
	readOut     func(outputDir string) (ai.Output, error)
}

var _ ai.Vendor = fakeVendor{}

func (f fakeVendor) Name() string { return f.name }

func (f fakeVendor) FindProgram() (string, error) {
	if f.findErr != nil {
		return "", f.findErr
	}
	return f.program, nil
}

func (f fakeVendor) ConversationOutputRoot(home string) string {
	if f.convRoot != nil {
		return f.convRoot(home)
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".fake-ai", "brain")
}

func (f fakeVendor) RenderHook(cfg ai.HookConfig) ([]byte, error) {
	if f.renderErr != nil {
		return nil, f.renderErr
	}
	if !ai.ValidAbsPath(cfg.ZKPath) || !ai.ValidAbsPath(cfg.PolicyPath) {
		return nil, errors.New("zk and policy paths must be valid absolute paths")
	}
	return []byte("#!/bin/sh\n"), nil
}

func (f fakeVendor) RenderHooksConfig(
	hookPath string,
) (hooksJSON, settingsJSON []byte, err error) {
	if f.renderErr != nil {
		return nil, nil, f.renderErr
	}
	if !ai.ValidAbsPath(hookPath) {
		return nil, nil, errors.New("hook path must be a valid absolute path")
	}
	return []byte(`{}`), []byte(`{}`), nil
}

func (f fakeVendor) ValidateInvocation(inv ai.Invocation) error {
	if f.validateErr != nil {
		return f.validateErr
	}
	if !ai.ValidAbsPath(inv.Program) || strings.TrimSpace(inv.Model) == "" {
		return errors.New("invalid invocation")
	}
	return nil
}

func (f fakeVendor) Start(
	ctx context.Context, inv ai.Invocation, runID, outputDir string,
) (*ai.PendingSession, error) {
	if err := f.ValidateInvocation(inv); err != nil {
		return nil, err
	}
	return ai.StartSession(ctx, ai.SessionSpec{
		RunID: runID, Program: inv.Program, Dir: inv.Workspace,
		OutputDir: outputDir,
		Env:       []string{"HOME=" + inv.Home, "PATH=/usr/bin:/bin"},
	})
}

func (f fakeVendor) ReadOutput(outputDir string) (ai.Output, error) {
	if f.readOut != nil {
		return f.readOut(outputDir)
	}
	data, err := ai.ReadPrivateFile(outputDir, ai.OutFile, ai.MaxOutputBytes+1)
	if err != nil {
		return ai.Output{}, err
	}
	return ai.DecodeOneObject[ai.Output](data, ai.MaxOutputBytes, false)
}

func (f fakeVendor) DecodeHookRequest(raw []byte) (ai.HookRequest, error) {
	if len(raw) > ai.MaxHookBytes {
		return ai.HookRequest{}, errors.New("tool request exceeds 1 MiB limit")
	}
	var payload struct {
		ConversationID        string      `json:"conversation_id"`
		ArtifactDirectoryPath string      `json:"artifact_directory_path"`
		Tool                  ai.HookTool `json:"tool"`
		ToolName              string      `json:"tool_name"`
		Path                  string      `json:"path"`
		Content               string      `json:"content"`
		CommandLine           string      `json:"command_line"`
		TaskAction            string      `json:"task_action"`
		TaskID                string      `json:"task_id"`
		Append                bool        `json:"append"`
		HasArtifactMetadata   bool        `json:"has_artifact_metadata"`
		BypassSandbox         bool        `json:"bypass_sandbox"`
		IsDaemon              bool        `json:"is_daemon"`
		DecodeErr             string      `json:"decode_err"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ai.HookRequest{}, err
	}
	req := ai.HookRequest{
		ConversationID:        payload.ConversationID,
		ArtifactDirectoryPath: payload.ArtifactDirectoryPath,
		Tool:                  payload.Tool,
		ToolName:              payload.ToolName,
		Path:                  payload.Path,
		Content:               payload.Content,
		CommandLine:           payload.CommandLine,
		TaskAction:            payload.TaskAction,
		TaskID:                payload.TaskID,
		Append:                payload.Append,
		HasArtifactMetadata:   payload.HasArtifactMetadata,
		BypassSandbox:         payload.BypassSandbox,
		IsDaemon:              payload.IsDaemon,
	}
	if payload.DecodeErr != "" {
		return req, errors.New(payload.DecodeErr)
	}
	return req, nil
}

func (f fakeVendor) BuildHookResponse(
	req ai.HookRequest, spec ai.ResponseSpec,
) ([]byte, error) {
	if f.buildErr != nil {
		return nil, f.buildErr
	}
	out := map[string]any{"decision": string(spec.Kind)}
	if spec.Kind == ai.ResponseDeny {
		out["reason"] = spec.Reason
	}
	if spec.Kind == ai.ResponseRewrite {
		out["decision"] = "allow"
		out["rewrite"] = ai.QuotePOSIX(spec.TryScript) + " -- " +
			ai.QuotePOSIX(req.CommandLine)
	}
	return json.Marshal(out)
}

func TestVendors(t *testing.T) {
	gemini := fakeVendor{name: "gemini"}
	reg := NewVendors(nil, fakeVendor{name: "   "}, gemini)

	got, err := reg.Lookup("gemini")
	if err != nil || got.Name() != "gemini" {
		t.Fatalf("Lookup(gemini) = %v, %v", got, err)
	}
	for _, bad := range []string{"", "   ", "claude", " gemini "} {
		if _, err := reg.Lookup(bad); err == nil {
			t.Errorf("Lookup(%q) unexpectedly succeeded", bad)
		}
	}

	// Zero-value Vendors never panics and rejects every lookup.
	var zero Vendors
	if _, err := zero.Lookup("gemini"); err == nil {
		t.Error("zero Vendors.Lookup(gemini) unexpectedly succeeded")
	}
	if _, err := zero.Lookup(""); err == nil {
		t.Error("zero Vendors.Lookup('') unexpectedly succeeded")
	}
}

type gateFixture struct {
	dir, checkout, material, output, convRoot, convDir string
	resultFile, tryScript, policyPath                  string
	policy                                             GatePolicy
	vendors                                            Vendors
}

func newGateFixture(t *testing.T) gateFixture {
	t.Helper()
	dir := t.TempDir()
	f := gateFixture{
		dir:        dir,
		checkout:   filepath.Join(dir, "checkout"),
		material:   filepath.Join(dir, "material"),
		output:     filepath.Join(dir, "output"),
		convRoot:   filepath.Join(dir, "brain"),
		convDir:    filepath.Join(dir, "brain", "conv-1"),
		resultFile: filepath.Join(dir, "control", "result.json"),
		tryScript:  filepath.Join(dir, "control", "try.sh"),
		policyPath: filepath.Join(dir, "control", "gate.json"),
		vendors:    NewVendors(fakeVendor{name: "fake"}),
	}
	for _, d := range []string{
		f.checkout, f.material, f.output, f.convDir,
		filepath.Dir(f.resultFile),
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		filepath.Join(f.checkout, "main.go"):        "package main\n",
		filepath.Join(f.material, "pullrequest.md"): "Pull request 1\n",
		filepath.Join(f.output, "long.txt"):         "long output\n",
		filepath.Join(f.convDir, "step.txt"):        "conv output\n",
		filepath.Join(dir, "secret.txt"):            "top-secret-token\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.policy = GatePolicy{
		RunID:       "run-1",
		Vendor:      "fake",
		CheckoutDir: f.checkout,
		MaterialDir: f.material,
		OutputDir:   f.output,
		ConvOutRoot: f.convRoot,
		TryScript:   f.tryScript,
		ResultFile:  f.resultFile,
		Form: form.Spec{
			Form:     form.SecurityReview,
			Version:  form.Version,
			Reviewer: "Gemini",
			Round:    1,
		},
	}
	writePolicy(t, f.policyPath, f.policy)
	return f
}

func writePolicy(t *testing.T, path string, p GatePolicy) {
	t.Helper()
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func runGate(
	t *testing.T, vendors Vendors, policyPath, input string,
) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := Gate(
		t.Context(), vendors, policyPath, strings.NewReader(input), &out,
	)
	return strings.TrimSpace(out.String()), err
}

func marshalReq(t *testing.T, fields map[string]any) string {
	t.Helper()
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestGateReadsAndSymlinkEscapes(t *testing.T) {
	f := newGateFixture(t)
	escapeLink := filepath.Join(f.checkout, "escape.txt")
	if err := os.Symlink(
		filepath.Join(f.dir, "secret.txt"), escapeLink,
	); err != nil {
		t.Fatal(err)
	}
	dirEscape := filepath.Join(f.checkout, "dir_escape")
	if err := os.Symlink(f.dir, dirEscape); err != nil {
		t.Fatal(err)
	}
	internalLink := filepath.Join(f.checkout, "same.go")
	if err := os.Symlink("main.go", internalLink); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(f.checkout, "sub")
	if err := os.Mkdir(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fifoPath := filepath.Join(f.checkout, "pipe")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatal(err)
	}
	unreadable := filepath.Join(f.checkout, "locked.go")
	if err := os.WriteFile(unreadable, []byte("x"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o600) })

	realCheckout, err := filepath.EvalSymlinks(f.checkout)
	if err != nil {
		t.Fatal(err)
	}

	readJSON := func(path, convID, artDir string) string {
		return marshalReq(t, map[string]any{
			"conversation_id":         convID,
			"artifact_directory_path": artDir,
			"tool":                    ai.HookToolRead,
			"tool_name":               "read_file",
			"path":                    path,
		})
	}

	allowed := []struct{ name, path, conv, art string }{
		{"checkout", filepath.Join(f.checkout, "main.go"), "conv-1", ""},
		{"real path", filepath.Join(realCheckout, "main.go"), "conv-1", ""},
		{"internal symlink", internalLink, "conv-1", ""},
		{"material", filepath.Join(f.material, "pullrequest.md"), "conv-1", ""},
		{"output dir", filepath.Join(f.output, "long.txt"), "conv-1", ""},
		{
			"conv output", filepath.Join(f.convDir, "step.txt"),
			"conv-1", f.convDir,
		},
	}
	for _, tc := range allowed {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			in := readJSON(tc.path, tc.conv, tc.art)
			got, err := runGate(t, f.vendors, f.policyPath, in)
			if err != nil || got != `{"decision":"allow"}` {
				t.Errorf("got %q, err=%v; want allow", got, err)
			}
		})
	}

	missingConvSub := filepath.Join(f.convRoot, "conv-2")
	denied := []struct{ name, path, conv, art string }{
		{"relative path", "main.go", "conv-1", ""},
		{"unclean dot", f.checkout + "/./main.go", "conv-1", ""},
		{"unclean dotdot", f.checkout + "/sub/../main.go", "conv-1", ""},
		{"unclean double slash", f.checkout + "//main.go", "conv-1", ""},
		{"unclean trailing slash", f.checkout + "/main.go/", "conv-1", ""},
		{"outside secret", filepath.Join(f.dir, "secret.txt"), "conv-1", ""},
		{"symlink escape", escapeLink, "conv-1", ""},
		{"dir symlink escape", dirEscape + "/secret.txt", "conv-1", ""},
		{"dotdot escape", f.checkout + "/../secret.txt", "conv-1", ""},
		{"directory", subDir, "conv-1", ""},
		{"root itself", f.checkout, "conv-1", ""},
		{"fifo", fifoPath, "conv-1", ""},
		{"missing file", filepath.Join(f.checkout, "nope.go"), "conv-1", ""},
		{"unreadable file", unreadable, "conv-1", ""},
		{
			"conv missing file", filepath.Join(f.convDir, "missing.txt"),
			"conv-1", f.convDir,
		},
		{
			"conv wrong art", filepath.Join(f.convDir, "step.txt"),
			"conv-1", f.dir,
		},
		{
			"conv empty art", filepath.Join(f.convDir, "step.txt"),
			"conv-1", "",
		},
		{
			"conv bad seg", filepath.Join(f.convDir, "step.txt"),
			"../x", f.convDir,
		},
		{
			"conv missing dir", filepath.Join(missingConvSub, "a.txt"),
			"conv-2", missingConvSub,
		},
	}
	for _, tc := range denied {
		t.Run("deny_"+tc.name, func(t *testing.T) {
			in := readJSON(tc.path, tc.conv, tc.art)
			got, err := runGate(t, f.vendors, f.policyPath, in)
			if err != nil || !strings.Contains(got, `"decision":"deny"`) {
				t.Errorf("got %q, err=%v; want deny", got, err)
			}
		})
	}

	// Probe errors when configured roots are missing or non-directory.
	p2 := f.policy
	p2.OutputDir = ""
	p2.CheckoutDir = filepath.Join(f.dir, "missing-dir")
	p2.MaterialDir = filepath.Join(f.dir, "secret.txt")
	p2.ConvOutRoot = filepath.Join(f.dir, "secret.txt")
	p2Path := filepath.Join(f.dir, "control", "gate2.json")
	writePolicy(t, p2Path, p2)
	got, err := runGate(t, f.vendors, p2Path,
		readJSON(filepath.Join(f.dir, "secret.txt", "a"), "conv-1",
			filepath.Join(f.dir, "secret.txt", "conv-1")))
	if err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Errorf("broken roots got %q, %v", got, err)
	}
	p2.ConvOutRoot = filepath.Join(f.dir, "missing-brain")
	writePolicy(t, p2Path, p2)
	got, err = runGate(t, f.vendors, p2Path,
		readJSON(filepath.Join(p2.ConvOutRoot, "conv-1", "a"), "conv-1",
			filepath.Join(p2.ConvOutRoot, "conv-1")))
	if err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Errorf("missing brain root got %q, %v", got, err)
	}
}

func TestGateCommandsTasksAndHandIn(t *testing.T) {
	f := newGateFixture(t)

	cmdInput := marshalReq(t, map[string]any{
		"conversation_id": "conv-1",
		"tool":            ai.HookToolCommand,
		"tool_name":       "run_command",
		"command_line":    "go test ./...",
	})
	got, err := runGate(t, f.vendors, f.policyPath, cmdInput)
	wantCmd := `'` + f.tryScript + `' -- 'go test ./...'`
	if err != nil || !strings.Contains(got, `"decision":"allow"`) ||
		!strings.Contains(got, wantCmd) {
		t.Fatalf("command got %q, err=%v", got, err)
	}

	taskJSON := func(action, taskID, convID string) string {
		return marshalReq(t, map[string]any{
			"conversation_id": convID,
			"tool":            ai.HookToolTask,
			"tool_name":       "manage_task",
			"task_action":     action,
			"task_id":         taskID,
		})
	}

	realConvID := "2920f524-360d-48a3-a75b-2c177428cd4c"
	realTaskID := realConvID + "/task-1669"
	for name, in := range map[string]string{
		"list":      taskJSON("list", "", "conv-1"),
		"plain id":  taskJSON("status", "task-1", "conv-1"),
		"scoped id": taskJSON("status", realTaskID, realConvID),
	} {
		if got, err := runGate(t, f.vendors, f.policyPath, in); err != nil ||
			got != `{"decision":"allow"}` {
			t.Fatalf("task %s = %q, %v", name, got, err)
		}
	}

	badTaskIDs := []string{
		"/a", "a/", "a//b", "a/b/c", ".", "..", "./a", "a/..",
		"a b", "a/b c", "a\nb", "a\x00b", realTaskID,
	}
	for _, id := range badTaskIDs {
		in := taskJSON("status", id, "conv-1")
		if got, err := runGate(t, f.vendors, f.policyPath, in); err != nil ||
			!strings.Contains(got, `"decision":"deny"`) {
			t.Errorf("bad task ID %q = %q, %v", id, got, err)
		}
	}

	if got, err := runGate(
		t, f.vendors, f.policyPath, taskJSON("list", "", ""),
	); err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("task without conv = %q, %v", got, err)
	}

	pOwned := f.policy
	pOwned.Conversation = "conv-1"
	pOwned.OwnedTasks = []string{"conv-1/task-1"}
	ownedPath := filepath.Join(f.dir, "control", "owned.json")
	writePolicy(t, ownedPath, pOwned)
	if got, err := runGate(
		t, f.vendors, ownedPath, taskJSON("status", "conv-1/task-1", "conv-1"),
	); err != nil || got != `{"decision":"allow"}` {
		t.Fatalf("owned task = %q, %v", got, err)
	}
	if got, err := runGate(
		t, f.vendors, ownedPath, taskJSON("kill", "other", "conv-1"),
	); err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("foreign task = %q, %v", got, err)
	}

	validForm := `{"form":"zk security review","version":1,` +
		`"verdict":"nothing must change","must_change":[],"earlier":[],` +
		`"text":"**Round 1 security review (Gemini)**\n` +
		`**Nothing must change**\n\nNone"}`
	writeReq := func(path, content string) string {
		return marshalReq(t, map[string]any{
			"tool":      ai.HookToolWrite,
			"tool_name": "write_file",
			"path":      path,
			"content":   content,
		})
	}
	if got, err := runGate(
		t, f.vendors, f.policyPath, writeReq(f.resultFile, `{}`),
	); err != nil || !strings.Contains(got, `"decision":"deny"`) ||
		!strings.Contains(got, "invalid result form:") {
		t.Fatalf("bad form hand-in = %q, %v", got, err)
	}
	if got, err := runGate(
		t, f.vendors, f.policyPath,
		writeReq(filepath.Join(f.checkout, "result.json"), `{}`),
	); err != nil || !strings.Contains(got, `"decision":"deny"`) ||
		strings.Contains(got, "invalid result form:") {
		t.Fatalf("permission must deny before form check = %q, %v", got, err)
	}
	if got, err := runGate(
		t, f.vendors, f.policyPath, writeReq(f.resultFile, validForm),
	); err != nil || got != `{"decision":"allow"}` {
		t.Fatalf("valid hand-in = %q, %v", got, err)
	}
	for name, target := range map[string]string{
		"relative":    "result.json",
		"unclean":     filepath.Dir(f.resultFile) + "/sub/../result.json",
		"wrong base":  filepath.Join(filepath.Dir(f.resultFile), "other.json"),
		"wrong dir":   filepath.Join(f.checkout, "result.json"),
		"missing dir": filepath.Join(f.dir, "nope", "result.json"),
	} {
		got, err := runGate(
			t, f.vendors, f.policyPath, writeReq(target, validForm),
		)
		if err != nil || !strings.Contains(got, `"decision":"deny"`) {
			t.Errorf("hand-in %s = %q, %v", name, got, err)
		}
	}

	// Symlink at result_file is rejected.
	if err := os.Symlink(
		filepath.Join(f.dir, "secret.txt"), f.resultFile,
	); err != nil {
		t.Fatal(err)
	}
	if got, err := runGate(
		t, f.vendors, f.policyPath, writeReq(f.resultFile, validForm),
	); err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("symlink hand-in = %q, %v", got, err)
	}
	_ = os.Remove(f.resultFile)

	// Missing, non-dir, and non-searchable (0400) result_file parent.
	pBadRes := f.policy
	pBadRes.ResultFile = filepath.Join(f.dir, "missing-dir", "result.json")
	badResPath := filepath.Join(f.dir, "control", "badres.json")
	writePolicy(t, badResPath, pBadRes)
	if got, err := runGate(
		t, f.vendors, badResPath, writeReq(pBadRes.ResultFile, validForm),
	); err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("missing result parent = %q, %v", got, err)
	}
	pBadRes.ResultFile = filepath.Join(f.dir, "secret.txt", "result.json")
	writePolicy(t, badResPath, pBadRes)
	if got, err := runGate(
		t, f.vendors, badResPath, writeReq(pBadRes.ResultFile, validForm),
	); err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("non-dir result parent = %q, %v", got, err)
	}
	noSearchDir := filepath.Join(f.dir, "nosearch")
	if err := os.Mkdir(noSearchDir, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(noSearchDir, 0o700) })
	pBadRes.ResultFile = filepath.Join(noSearchDir, "result.json")
	writePolicy(t, badResPath, pBadRes)
	if got, err := runGate(
		t, f.vendors, badResPath, writeReq(pBadRes.ResultFile, validForm),
	); err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("non-searchable result dir = %q, %v", got, err)
	}

	// HookToolOther with nil error, decode error, malformed JSON, nil stdin,
	// and > 1 MiB input all deny cleanly.
	otherTool := marshalReq(t, map[string]any{
		"tool": ai.HookToolOther, "tool_name": "edit_file",
	})
	if got, err := runGate(t, f.vendors, f.policyPath, otherTool); err != nil ||
		!strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("other tool = %q, %v", got, err)
	}
	decodeErrReq := marshalReq(t, map[string]any{
		"tool_name": "edit_file", "decode_err": "tool not permitted",
	})
	if got, err := runGate(
		t, f.vendors, f.policyPath, decodeErrReq,
	); err != nil || !strings.Contains(got, "tool not permitted") {
		t.Fatalf("decode err = %q, %v", got, err)
	}
	if got, err := runGate(t, f.vendors, f.policyPath, `{broken`); err != nil ||
		!strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("broken json = %q, %v", got, err)
	}
	var nilOut bytes.Buffer
	if err := Gate(
		t.Context(), f.vendors, f.policyPath, nil, &nilOut,
	); err != nil || !strings.Contains(nilOut.String(), `"decision":"deny"`) {
		t.Fatalf("nil stdin = %q, %v", nilOut.String(), err)
	}
	huge := strings.Repeat("a", ai.MaxHookBytes+5)
	if got, err := runGate(t, f.vendors, f.policyPath, huge); err != nil ||
		!strings.Contains(got, "1 MiB") {
		t.Fatalf("oversized = %q, %v", got, err)
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestGateFailClosedErrors(t *testing.T) {
	f := newGateFixture(t)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Gate(
		ctx, f.vendors, f.policyPath, strings.NewReader("{}"), io.Discard,
	); err == nil {
		t.Error("expected cancelled context error")
	}

	// Unknown vendor and zero Vendors fail closed BEFORE reading stdin.
	for name, vs := range map[string]Vendors{
		"zero vendors":    {},
		"other vendor":    NewVendors(fakeVendor{name: "other"}),
		"nil vendor only": NewVendors(nil),
	} {
		var out bytes.Buffer
		err := Gate(t.Context(), vs, f.policyPath, errReader{}, &out)
		if err == nil || strings.Contains(err.Error(), "boom") || out.Len() != 0 {
			t.Errorf("%s: err=%v out=%q", name, err, out.String())
		}
	}

	// BuildHookResponse error fails closed without writing stdout.
	badVendors := NewVendors(fakeVendor{
		name: "fake", buildErr: errors.New("encode failed"),
	})
	var out bytes.Buffer
	err := Gate(
		t.Context(), badVendors, f.policyPath, strings.NewReader(`{}`), &out,
	)
	if err == nil || out.Len() != 0 {
		t.Errorf("buildErr: err=%v out=%q", err, out.String())
	}

	symPolicy := filepath.Join(f.dir, "control", "sym.json")
	if err := os.Symlink(f.policyPath, symPolicy); err != nil {
		t.Fatal(err)
	}
	unreadablePolicy := filepath.Join(f.dir, "control", "locked.json")
	if err := os.WriteFile(unreadablePolicy, []byte("{}"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadablePolicy, 0o600) })
	bigPolicy := filepath.Join(f.dir, "control", "big.json")
	big := bytes.Repeat([]byte(" "), ai.MaxHookBytes+2)
	if err := os.WriteFile(bigPolicy, big, 0o600); err != nil {
		t.Fatal(err)
	}
	badJSONPolicy := filepath.Join(f.dir, "control", "bad.json")
	if err := os.WriteFile(
		badJSONPolicy, []byte(`{"unknown":1}`), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	trailingPolicy := filepath.Join(f.dir, "control", "trail.json")
	data, _ := json.Marshal(f.policy)
	if err := os.WriteFile(
		trailingPolicy, append(data, "{}"...), 0o600,
	); err != nil {
		t.Fatal(err)
	}

	badPolicies := []string{
		"",
		filepath.Join(f.dir, "no-such-dir", "gate.json"),
		filepath.Join(f.dir, "control", "missing.json"),
		symPolicy,
		unreadablePolicy,
		bigPolicy,
		badJSONPolicy,
		trailingPolicy,
	}
	for _, p := range badPolicies {
		var out bytes.Buffer
		err := Gate(t.Context(), f.vendors, p, strings.NewReader("{}"), &out)
		if err == nil || out.Len() != 0 {
			t.Errorf("policy %q: err=%v, out=%q", p, err, out.String())
		}
	}

	for name, mut := range map[string]func(*GatePolicy){
		"empty run_id":   func(p *GatePolicy) { p.RunID = "" },
		"empty vendor":   func(p *GatePolicy) { p.Vendor = "  " },
		"relative path":  func(p *GatePolicy) { p.CheckoutDir = "rel" },
		"root slash":     func(p *GatePolicy) { p.MaterialDir = "/" },
		"bad output dir": func(p *GatePolicy) { p.OutputDir = "rel" },
		"bad conv root":  func(p *GatePolicy) { p.ConvOutRoot = "rel" },
		"bad form spec":  func(p *GatePolicy) { p.Form.Form = "bad" },
	} {
		p := f.policy
		mut(&p)
		path := filepath.Join(f.dir, "control", "inv-"+name+".json")
		writePolicy(t, path, p)
		if _, err := runGate(t, f.vendors, path, `{}`); err == nil {
			t.Errorf("invalid policy %s unexpectedly succeeded", name)
		}
	}

	if err := Gate(
		t.Context(), f.vendors, f.policyPath, errReader{}, io.Discard,
	); err == nil {
		t.Error("expected stdin read error")
	}
}
