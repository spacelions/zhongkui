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
	"github.com/spacelions/zhongkui/internal/sharedkernel"
)

type fakeAdapter struct {
	name     string
	program  string
	progErr  error
	progFn   func(ai.Assignment) (ai.Program, error)
	replyErr error
	reportFn func(outputDir, fileName string) (ai.Report, error)
}

var _ ai.Adapter = fakeAdapter{}

func (f fakeAdapter) Name() string { return f.name }

func (f fakeAdapter) Prepare(a ai.Assignment) (ai.Program, error) {
	if f.progFn != nil {
		return f.progFn(a)
	}
	if f.progErr != nil {
		return ai.Program{}, f.progErr
	}
	if _, err := sharedkernel.ParseAbsPath(f.program); err != nil || strings.TrimSpace(a.Model) == "" {
		return ai.Program{}, errors.New("invalid assignment")
	}
	var hook strings.Builder
	hook.WriteString("#!/bin/sh\nexec")
	for _, w := range a.Gate {
		hook.WriteString(" " + ai.QuotePOSIX(w))
	}
	hook.WriteByte('\n')
	return ai.Program{
		Path: f.program,
		Args: []string{"--model", a.Model, "--prompt", a.Instructions},
		Dir:  a.WorkDir,
		Env: []string{
			"HOME=" + a.Home, "PATH=/usr/bin:/bin", "TMPDIR=" + a.TmpDir,
		},
		Files: []ai.File{
			{Path: "hook.sh", Data: []byte(hook.String()), Executable: true},
			{Path: "config.json", Data: []byte(`{}`)},
			{Path: "form.json", Data: a.Form},
			{Path: filepath.Join("workspace", "vendor", "hooks.json"), Data: []byte(`{}`)},
		},
	}, nil
}

func (f fakeAdapter) ReadReport(outputDir, fileName string) (ai.Report, error) {
	if f.reportFn != nil {
		return f.reportFn(outputDir, fileName)
	}
	data, err := ai.ReadPrivateFile(outputDir, fileName, ai.MaxOutputBytes+1)
	if err != nil {
		return ai.Report{}, err
	}
	var raw struct {
		Session string          `json:"session"`
		Done    bool            `json:"done"`
		Failure string          `json:"failure"`
		Result  json.RawMessage `json:"result"`
	}
	raw, err = ai.DecodeOneObject[struct {
		Session string          `json:"session"`
		Done    bool            `json:"done"`
		Failure string          `json:"failure"`
		Result  json.RawMessage `json:"result"`
	}](data, ai.MaxOutputBytes, false)
	if err != nil {
		return ai.Report{}, err
	}
	return ai.Report{
		Done:    raw.Done,
		Failure: raw.Failure,
		Result:  raw.Result,
		Session: raw.Session,
	}, nil
}

func (f fakeAdapter) Reply(
	home string, raw []byte, decide func(ai.ToolUse) ai.Decision,
) ([]byte, error) {
	if f.replyErr != nil {
		return nil, f.replyErr
	}
	use := decodeFakeToolUse(home, raw)
	dec := decide(use)
	out := map[string]any{"decision": string(dec.Kind)}
	if dec.Kind == ai.DecisionDeny {
		out["reason"] = dec.Reason
	}
	if dec.Kind == ai.DecisionRewrite {
		out["decision"] = "allow"
		out["rewrite"] = dec.Command
	}
	return json.Marshal(out)
}

func decodeFakeToolUse(home string, raw []byte) ai.ToolUse {
	if len(raw) > ai.MaxHookBytes {
		return ai.ToolUse{
			Kind:    ai.ToolUnreadable,
			Problem: "tool request exceeds 1 MiB limit",
		}
	}
	var payload struct {
		Kind       ai.ToolKind   `json:"kind"`
		Name       string        `json:"name"`
		Path       string        `json:"path"`
		Content    string        `json:"content"`
		Append     bool          `json:"append"`
		Extras     bool          `json:"extras"`
		Command    string        `json:"command"`
		Unconfined bool          `json:"unconfined"`
		Detached   bool          `json:"detached"`
		Task       ai.TaskAction `json:"task"`
		TaskID     string        `json:"task_id"`
		OwnTask    bool          `json:"own_task"`
		OwnOutput  []string      `json:"own_output"`
		Session    string        `json:"session"`
		Problem    string        `json:"problem"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ai.ToolUse{Kind: ai.ToolUnreadable, Problem: err.Error()}
	}
	ownOut := payload.OwnOutput
	if len(ownOut) == 0 && home != "" && payload.Session != "" {
		ownOut = []string{filepath.Join(home, "sessions", payload.Session)}
	}
	return ai.ToolUse{
		Kind:       payload.Kind,
		Name:       payload.Name,
		Path:       payload.Path,
		Content:    payload.Content,
		Append:     payload.Append,
		Extras:     payload.Extras,
		Command:    payload.Command,
		Unconfined: payload.Unconfined,
		Detached:   payload.Detached,
		Task:       payload.Task,
		TaskID:     payload.TaskID,
		OwnTask:    payload.OwnTask,
		OwnOutput:  ownOut,
		Problem:    payload.Problem,
	}
}

type gateFixture struct {
	dir, home, checkout, material, ownDir string
	resultFile, tryScript, policyPath     string
	policy                                GatePolicy
	gate                                  Gate
}

func newGateFixture(t *testing.T) gateFixture {
	t.Helper()
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	f := gateFixture{
		dir:        dir,
		home:       home,
		checkout:   filepath.Join(dir, "checkout"),
		material:   filepath.Join(dir, "material"),
		ownDir:     filepath.Join(home, "sessions", "sess-1"),
		resultFile: filepath.Join(dir, "control", "result.json"),
		tryScript:  filepath.Join(dir, "control", "try.sh"),
		policyPath: filepath.Join(dir, "control", "gate.json"),
		gate:       NewGate(ai.NewRegistry(fakeAdapter{name: "fake"}).Reply),
	}
	for _, d := range []string{
		f.checkout, f.material, f.ownDir, filepath.Dir(f.resultFile),
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		filepath.Join(f.checkout, "main.go"):        "package main\n",
		filepath.Join(f.material, "pullrequest.md"): "Pull request 1\n",
		filepath.Join(f.ownDir, "step.txt"):         "session output\n",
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
		Home:        f.home,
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
	t *testing.T, gate Gate, policyPath, input string,
) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := gate.Evaluate(
		t.Context(), policyPath, strings.NewReader(input), &out,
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

	readJSON := func(path, session string, ownOut ...string) string {
		m := map[string]any{
			"kind":    ai.ToolRead,
			"name":    "read_file",
			"path":    path,
			"session": session,
		}
		if len(ownOut) > 0 {
			m["own_output"] = ownOut
		}
		return marshalReq(t, m)
	}

	allowed := []struct{ name, path, session string }{
		{"checkout", filepath.Join(f.checkout, "main.go"), "sess-1"},
		{"real path", filepath.Join(realCheckout, "main.go"), "sess-1"},
		{"internal symlink", internalLink, "sess-1"},
		{"material", filepath.Join(f.material, "pullrequest.md"), "sess-1"},
		{"own output", filepath.Join(f.ownDir, "step.txt"), "sess-1"},
	}
	for _, tc := range allowed {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			in := readJSON(tc.path, tc.session)
			got, err := runGate(t, f.gate, f.policyPath, in)
			if err != nil || got != `{"decision":"allow"}` {
				t.Errorf("got %q, err=%v; want allow", got, err)
			}
		})
	}

	missingOwnSub := filepath.Join(f.home, "sessions", "sess-2")
	denied := []struct {
		name, path, session string
		ownOut              []string
	}{
		{"relative path", "main.go", "sess-1", nil},
		{"unclean dot", f.checkout + "/./main.go", "sess-1", nil},
		{"unclean dotdot", f.checkout + "/sub/../main.go", "sess-1", nil},
		{"unclean double slash", f.checkout + "//main.go", "sess-1", nil},
		{"unclean trailing slash", f.checkout + "/main.go/", "sess-1", nil},
		{"outside secret", filepath.Join(f.dir, "secret.txt"), "sess-1", nil},
		{"symlink escape", escapeLink, "sess-1", nil},
		{"dir symlink escape", dirEscape + "/secret.txt", "sess-1", nil},
		{"dotdot escape", f.checkout + "/../secret.txt", "sess-1", nil},
		{"directory", subDir, "sess-1", nil},
		{"root itself", f.checkout, "sess-1", nil},
		{"fifo", fifoPath, "sess-1", nil},
		{"missing file", filepath.Join(f.checkout, "nope.go"), "sess-1", nil},
		{"unreadable file", unreadable, "sess-1", nil},
		{"own missing file", filepath.Join(f.ownDir, "missing.txt"), "sess-1", nil},
		{"own empty dir entry", filepath.Join(f.ownDir, "step.txt"), "", []string{""}},
		{"own missing dir", filepath.Join(missingOwnSub, "a.txt"), "sess-2", nil},
	}
	for _, tc := range denied {
		t.Run("deny_"+tc.name, func(t *testing.T) {
			in := readJSON(tc.path, tc.session, tc.ownOut...)
			got, err := runGate(t, f.gate, f.policyPath, in)
			if err != nil || !strings.Contains(got, `"decision":"deny"`) {
				t.Errorf("got %q, err=%v; want deny", got, err)
			}
		})
	}

	// Probe errors when configured roots are missing or non-directory, and
	// own output denied when policy pins no home.
	p2 := f.policy
	p2.Home = ""
	p2.CheckoutDir = filepath.Join(f.dir, "missing-dir")
	p2.MaterialDir = filepath.Join(f.dir, "secret.txt")
	p2Path := filepath.Join(f.dir, "control", "gate2.json")
	writePolicy(t, p2Path, p2)
	got, err := runGate(t, f.gate, p2Path,
		readJSON(filepath.Join(f.ownDir, "step.txt"), "", f.ownDir))
	if err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Errorf("disabled own output got %q, %v", got, err)
	}
	got, err = runGate(t, f.gate, p2Path,
		readJSON(filepath.Join(f.dir, "secret.txt", "a"), ""))
	if err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Errorf("broken roots got %q, %v", got, err)
	}
}

func TestGateCommandsTasksAndHandIn(t *testing.T) {
	f := newGateFixture(t)

	cmdInput := marshalReq(t, map[string]any{
		"kind":    ai.ToolCommand,
		"name":    "run_command",
		"command": "go test './...'",
	})
	got, err := runGate(t, f.gate, f.policyPath, cmdInput)
	wantCmd := `'` + f.tryScript + `' -- 'go test '\''./...'\'''`
	var cmdReply struct {
		Decision string `json:"decision"`
		Rewrite  string `json:"rewrite"`
	}
	if err != nil || json.Unmarshal([]byte(got), &cmdReply) != nil ||
		cmdReply.Decision != "allow" || cmdReply.Rewrite != wantCmd {
		t.Fatalf("command got %q, err=%v; want rewrite %q", got, err, wantCmd)
	}
	// Detached command is refused through the real gate path.
	detachedInput := marshalReq(t, map[string]any{
		"kind": ai.ToolCommand, "name": "run_command",
		"command": "go test ./...", "detached": true,
	})
	if got, err := runGate(t, f.gate, f.policyPath, detachedInput); err != nil ||
		!strings.Contains(got, `"decision":"deny"`) ||
		!strings.Contains(got, "detached") {
		t.Fatalf("detached command = %q, %v", got, err)
	}

	taskJSON := func(action ai.TaskAction, taskID string, owned bool) string {
		return marshalReq(t, map[string]any{
			"kind":     ai.ToolTask,
			"name":     "manage_task",
			"task":     action,
			"task_id":  taskID,
			"own_task": owned,
		})
	}

	for name, in := range map[string]string{
		"list":    taskJSON(ai.TaskList, "", true),
		"inspect": taskJSON(ai.TaskInspect, "task-1", true),
		"stop":    taskJSON(ai.TaskStop, "task-1", true),
	} {
		if got, err := runGate(t, f.gate, f.policyPath, in); err != nil ||
			got != `{"decision":"allow"}` {
			t.Fatalf("task %s = %q, %v", name, got, err)
		}
	}
	for name, in := range map[string]string{
		"unowned": taskJSON(ai.TaskInspect, "task-1", false),
		"answer":  taskJSON(ai.TaskAnswer, "task-1", true),
		"other":   taskJSON(ai.TaskOther, "task-1", true),
	} {
		if got, err := runGate(t, f.gate, f.policyPath, in); err != nil ||
			!strings.Contains(got, `"decision":"deny"`) {
			t.Errorf("task %s = %q, %v", name, got, err)
		}
	}

	validForm := `{"form":"zk security review","version":1,` +
		`"verdict":"nothing must change","must_change":[],"earlier":[],` +
		`"text":"**Round 1 security review (Gemini)**\n` +
		`**Nothing must change**\n\nNone"}`
	writeReq := func(path, content string) string {
		return marshalReq(t, map[string]any{
			"kind":    ai.ToolWrite,
			"name":    "write_file",
			"path":    path,
			"content": content,
		})
	}
	if got, err := runGate(
		t, f.gate, f.policyPath, writeReq(f.resultFile, `{}`),
	); err != nil || !strings.Contains(got, `"decision":"deny"`) ||
		!strings.Contains(got, "invalid result form:") {
		t.Fatalf("bad form hand-in = %q, %v", got, err)
	}
	if got, err := runGate(
		t, f.gate, f.policyPath,
		writeReq(filepath.Join(f.checkout, "result.json"), `{}`),
	); err != nil || !strings.Contains(got, `"decision":"deny"`) ||
		strings.Contains(got, "invalid result form:") {
		t.Fatalf("permission must deny before form check = %q, %v", got, err)
	}
	if got, err := runGate(
		t, f.gate, f.policyPath, writeReq(f.resultFile, validForm),
	); err != nil || got != `{"decision":"allow"}` {
		t.Fatalf("valid hand-in = %q, %v", got, err)
	}
	for name, fields := range map[string]map[string]any{
		"append": {"kind": ai.ToolWrite, "name": "write_file", "path": f.resultFile, "content": validForm, "append": true},
		"extras": {"kind": ai.ToolWrite, "name": "write_file", "path": f.resultFile, "content": validForm, "extras": true},
	} {
		if got, err := runGate(t, f.gate, f.policyPath, marshalReq(t, fields)); err != nil ||
			!strings.Contains(got, `"decision":"deny"`) {
			t.Errorf("hand-in %s = %q, %v", name, got, err)
		}
	}
	for name, target := range map[string]string{
		"relative":    "result.json",
		"unclean":     filepath.Dir(f.resultFile) + "/sub/../result.json",
		"wrong base":  filepath.Join(filepath.Dir(f.resultFile), "other.json"),
		"wrong dir":   filepath.Join(f.checkout, "result.json"),
		"missing dir": filepath.Join(f.dir, "nope", "result.json"),
	} {
		got, err := runGate(
			t, f.gate, f.policyPath, writeReq(target, validForm),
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
		t, f.gate, f.policyPath, writeReq(f.resultFile, validForm),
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
		t, f.gate, badResPath, writeReq(pBadRes.ResultFile, validForm),
	); err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("missing result parent = %q, %v", got, err)
	}
	pBadRes.ResultFile = filepath.Join(f.dir, "secret.txt", "result.json")
	writePolicy(t, badResPath, pBadRes)
	if got, err := runGate(
		t, f.gate, badResPath, writeReq(pBadRes.ResultFile, validForm),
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
		t, f.gate, badResPath, writeReq(pBadRes.ResultFile, validForm),
	); err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("non-searchable result dir = %q, %v", got, err)
	}

	// ToolOther, ToolUnreadable, malformed JSON, nil stdin, and > 1 MiB input
	// all reach check.Permission and deny cleanly.
	otherTool := marshalReq(t, map[string]any{
		"kind": ai.ToolOther, "name": "edit_file",
	})
	if got, err := runGate(t, f.gate, f.policyPath, otherTool); err != nil ||
		!strings.Contains(got, "tool edit_file is not allowed") {
		t.Fatalf("other tool = %q, %v", got, err)
	}
	unreadableReq := marshalReq(t, map[string]any{
		"kind": ai.ToolUnreadable, "name": "read_file", "problem": "bad args",
	})
	if got, err := runGate(
		t, f.gate, f.policyPath, unreadableReq,
	); err != nil || !strings.Contains(got, "bad args") {
		t.Fatalf("unreadable = %q, %v", got, err)
	}
	if got, err := runGate(t, f.gate, f.policyPath, `{broken`); err != nil ||
		!strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("broken json = %q, %v", got, err)
	}
	var nilOut bytes.Buffer
	if err := f.gate.Evaluate(
		t.Context(), f.policyPath, nil, &nilOut,
	); err != nil || !strings.Contains(nilOut.String(), `"decision":"deny"`) {
		t.Fatalf("nil stdin = %q, %v", nilOut.String(), err)
	}
	huge := strings.Repeat("a", ai.MaxHookBytes+5)
	if got, err := runGate(t, f.gate, f.policyPath, huge); err != nil ||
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
	if err := f.gate.Evaluate(
		ctx, f.policyPath, strings.NewReader("{}"), io.Discard,
	); err == nil {
		t.Error("expected cancelled context error")
	}

	// Nil reply hook fails closed with ai.ErrVendor BEFORE reading stdin.
	var nilOut bytes.Buffer
	if err := NewGate(nil).Evaluate(
		t.Context(), f.policyPath, errReader{}, &nilOut,
	); !errors.Is(err, ai.ErrVendor) || nilOut.Len() != 0 {
		t.Errorf("nil reply hook: err=%v out=%q", err, nilOut.String())
	}

	// Zero Registry and unknown vendor fail closed with ai.ErrVendor without writing stdout.
	for name, reply := range map[string]ReplyHook{
		"zero registry":    (ai.Registry{}).Reply,
		"other vendor":     ai.NewRegistry(fakeAdapter{name: "other"}).Reply,
		"nil adapter only": ai.NewRegistry(nil).Reply,
	} {
		var out bytes.Buffer
		err := NewGate(reply).Evaluate(
			t.Context(), f.policyPath, strings.NewReader(`{}`), &out,
		)
		if !errors.Is(err, ai.ErrVendor) || out.Len() != 0 {
			t.Errorf("%s: err=%v out=%q", name, err, out.String())
		}
	}

	// Reply error fails closed without writing stdout.
	badGate := NewGate(ai.NewRegistry(fakeAdapter{
		name: "fake", replyErr: errors.New("encode failed"),
	}).Reply)
	var out bytes.Buffer
	err := badGate.Evaluate(
		t.Context(), f.policyPath, strings.NewReader(`{}`), &out,
	)
	if err == nil || out.Len() != 0 {
		t.Errorf("replyErr: err=%v out=%q", err, out.String())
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
		err := f.gate.Evaluate(t.Context(), p, strings.NewReader("{}"), &out)
		if err == nil || out.Len() != 0 {
			t.Errorf("policy %q: err=%v, out=%q", p, err, out.String())
		}
	}

	for name, mut := range map[string]func(*GatePolicy){
		"empty run_id":  func(p *GatePolicy) { p.RunID = "" },
		"empty vendor":  func(p *GatePolicy) { p.Vendor = "  " },
		"relative path": func(p *GatePolicy) { p.CheckoutDir = "rel" },
		"root slash":    func(p *GatePolicy) { p.MaterialDir = "/" },
		"double slash":  func(p *GatePolicy) { p.MaterialDir = "//" },
		"dot root":      func(p *GatePolicy) { p.MaterialDir = "/." },
		"dotdot root":   func(p *GatePolicy) { p.MaterialDir = "/a/.." },
		"bad home":      func(p *GatePolicy) { p.Home = "rel" },
		"bad form spec": func(p *GatePolicy) { p.Form.Form = "bad" },
	} {
		p := f.policy
		mut(&p)
		path := filepath.Join(f.dir, "control", "inv-"+name+".json")
		writePolicy(t, path, p)
		if _, err := runGate(t, f.gate, path, `{}`); err == nil {
			t.Errorf("invalid policy %s unexpectedly succeeded", name)
		}
	}

	if err := f.gate.Evaluate(
		t.Context(), f.policyPath, errReader{}, io.Discard,
	); err == nil {
		t.Error("expected stdin read error")
	}
}
