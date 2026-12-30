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
	"github.com/spacelions/zhongkui/internal/check"
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/testutil"
)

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
		ownDir:     filepath.Join(home, ".gemini", "antigravity-cli", "brain", "sess-1"),
		resultFile: filepath.Join(dir, "control", "result.json"),
		tryScript:  filepath.Join(dir, "control", "try.sh"),
		policyPath: filepath.Join(dir, "control", "gate.json"),
		gate:       NewGate(ai.NewReplyQuery()),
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
		Vendor:      "gemini",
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
		return testutil.AgyHookRequest(
			t, convID, artDir, "read_file", map[string]any{"Path": path},
		)
	}

	allowed := []struct{ name, path, conv, art string }{
		{"checkout", filepath.Join(f.checkout, "main.go"), "sess-1", ""},
		{"real path", filepath.Join(realCheckout, "main.go"), "sess-1", ""},
		{"internal symlink", internalLink, "sess-1", ""},
		{"material", filepath.Join(f.material, "pullrequest.md"), "sess-1", ""},
		{"own output", filepath.Join(f.ownDir, "step.txt"), "sess-1", f.ownDir},
	}
	for _, tc := range allowed {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			in := readJSON(tc.path, tc.conv, tc.art)
			got, err := runGate(t, f.gate, f.policyPath, in)
			if err != nil || got != `{"decision":"allow"}` {
				t.Errorf("got %q, err=%v; want allow", got, err)
			}
		})
	}

	missingOwnSub := filepath.Join(filepath.Dir(f.ownDir), "sess-2")
	denied := []struct{ name, path, conv, art string }{
		{"relative path", "main.go", "sess-1", ""},
		{"unclean dot", f.checkout + "/./main.go", "sess-1", ""},
		{"unclean dotdot", f.checkout + "/sub/../main.go", "sess-1", ""},
		{"unclean double slash", f.checkout + "//main.go", "sess-1", ""},
		{"unclean trailing slash", f.checkout + "/main.go/", "sess-1", ""},
		{"outside secret", filepath.Join(f.dir, "secret.txt"), "sess-1", ""},
		{"symlink escape", escapeLink, "sess-1", ""},
		{"dir symlink escape", dirEscape + "/secret.txt", "sess-1", ""},
		{"dotdot escape", f.checkout + "/../secret.txt", "sess-1", ""},
		{"directory", subDir, "sess-1", ""},
		{"root itself", f.checkout, "sess-1", ""},
		{"fifo", fifoPath, "sess-1", ""},
		{"missing file", filepath.Join(f.checkout, "nope.go"), "sess-1", ""},
		{"unreadable file", unreadable, "sess-1", ""},
		{"own missing file", filepath.Join(f.ownDir, "missing.txt"), "sess-1", f.ownDir},
		{"own empty art", filepath.Join(f.ownDir, "step.txt"), "sess-1", ""},
		{"own missing dir", filepath.Join(missingOwnSub, "a.txt"), "sess-2", missingOwnSub},
	}
	for _, tc := range denied {
		t.Run("deny_"+tc.name, func(t *testing.T) {
			in := readJSON(tc.path, tc.conv, tc.art)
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
		readJSON(filepath.Join(f.ownDir, "step.txt"), "sess-1", f.ownDir))
	if err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Errorf("disabled own output got %q, %v", got, err)
	}
	got, err = runGate(t, f.gate, p2Path,
		readJSON(filepath.Join(f.dir, "secret.txt", "a"), "sess-1", ""))
	if err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Errorf("broken roots got %q, %v", got, err)
	}

	// Exercise empty OwnOutput slice entry guard directly in resolveReadTarget.
	var tool check.ToolRequest
	resolveReadTarget(f.policy, ai.ToolUse{
		Kind: ai.ToolRead, Path: filepath.Join(f.ownDir, "step.txt"),
		OwnOutput: []string{""},
	}, &tool)
	if tool.ReadDeniedReason == "" {
		t.Error("empty own output entry did not deny read")
	}
}

func TestGateCommandsTasksAndHandIn(t *testing.T) {
	f := newGateFixture(t)

	cmdInput := testutil.AgyHookRequest(t, "sess-1", "", "run_command", map[string]any{
		"CommandLine": "go test './...'",
	})
	got, err := runGate(t, f.gate, f.policyPath, cmdInput)
	wantCmd := `'` + f.tryScript + `' -- 'go test '\''./...'\'''`
	var cmdReply struct {
		Decision  string `json:"decision"`
		Overwrite struct {
			CommandLine   string `json:"CommandLine"`
			BypassSandbox bool   `json:"BypassSandbox"`
		} `json:"overwrite"`
	}
	if err != nil || json.Unmarshal([]byte(got), &cmdReply) != nil ||
		cmdReply.Decision != "allow" || !cmdReply.Overwrite.BypassSandbox ||
		cmdReply.Overwrite.CommandLine != wantCmd {
		t.Fatalf("command got %q, err=%v; want rewrite %q", got, err, wantCmd)
	}

	// Detached command is refused through the real gate path.
	detachedInput := testutil.AgyHookRequest(t, "sess-1", "", "run_command", map[string]any{
		"CommandLine": "go test ./...",
		"IsDaemon":    true,
	})
	if got, err := runGate(t, f.gate, f.policyPath, detachedInput); err != nil ||
		!strings.Contains(got, `"decision":"deny"`) ||
		!strings.Contains(got, "detached") {
		t.Fatalf("detached command = %q, %v", got, err)
	}

	taskJSON := func(action, taskID, convID string) string {
		args := map[string]any{"Action": action}
		if taskID != "" {
			args["TaskId"] = taskID
		}
		return testutil.AgyHookRequest(t, convID, "", "manage_task", args)
	}

	for name, in := range map[string]string{
		"list":    taskJSON("list", "", "sess-1"),
		"inspect": taskJSON("status", "sess-1/task-1", "sess-1"),
		"stop":    taskJSON("kill", "task-1", "sess-1"),
	} {
		if got, err := runGate(t, f.gate, f.policyPath, in); err != nil ||
			got != `{"decision":"allow"}` {
			t.Fatalf("task %s = %q, %v", name, got, err)
		}
	}
	for name, in := range map[string]string{
		"unowned": taskJSON("status", "other/task-1", "sess-1"),
		"answer":  taskJSON("send_input", "task-1", "sess-1"),
		"other":   taskJSON("resume", "task-1", "sess-1"),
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
		return testutil.AgyHookRequest(t, "sess-1", "", "write_file", map[string]any{
			"Path":    path,
			"Content": content,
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
	// Appending hand-in and hand-in with extra metadata are both refused.
	appendReq := testutil.AgyHookRequest(t, "sess-1", "", "write_file", map[string]any{
		"Path": f.resultFile, "Content": validForm, "Append": true,
	})
	if got, err := runGate(t, f.gate, f.policyPath, appendReq); err != nil ||
		!strings.Contains(got, `"decision":"deny"`) ||
		!strings.Contains(got, "not append") {
		t.Fatalf("append hand-in = %q, %v", got, err)
	}
	extrasReq := testutil.AgyHookRequest(t, "sess-1", "", "write_file", map[string]any{
		"Path": f.resultFile, "Content": validForm,
		"ArtifactMetadata": map[string]any{"UserFacing": true},
	})
	if got, err := runGate(t, f.gate, f.policyPath, extrasReq); err != nil ||
		!strings.Contains(got, `"decision":"deny"`) ||
		!strings.Contains(got, "extra metadata") {
		t.Fatalf("extras hand-in = %q, %v", got, err)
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

	// Unknown tool, unreadable request, broken JSON, nil stdin, and > 1 MiB
	// input all reach check.Permission and deny cleanly.
	otherTool := testutil.AgyHookRequest(t, "sess-1", "", "edit_file", map[string]any{
		"Path": "/a",
	})
	if got, err := runGate(t, f.gate, f.policyPath, otherTool); err != nil ||
		!strings.Contains(got, "tool edit_file is not allowed") {
		t.Fatalf("other tool = %q, %v", got, err)
	}
	badArgs := testutil.AgyHookRequest(t, "sess-1", "", "read_file", map[string]any{
		"Extra": 1,
	})
	if got, err := runGate(t, f.gate, f.policyPath, badArgs); err != nil ||
		!strings.Contains(got, `"decision":"deny"`) {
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

	// Unknown vendor fails closed with ai.ErrVendor without writing stdout.
	unknownPol := f.policy
	unknownPol.Vendor = "claude"
	unknownPath := filepath.Join(f.dir, "control", "unknown-vendor.json")
	writePolicy(t, unknownPath, unknownPol)
	var out bytes.Buffer
	if err := f.gate.Evaluate(
		t.Context(), unknownPath, strings.NewReader(`{}`), &out,
	); !errors.Is(err, ai.ErrVendor) || out.Len() != 0 {
		t.Errorf("unknown vendor: err=%v out=%q", err, out.String())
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
