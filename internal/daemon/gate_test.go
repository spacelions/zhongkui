package daemon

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

	"github.com/spacelions/zhongkui/internal/workflow"
)

type gateFixture struct {
	dir, checkout, material, output, convRoot, convDir string
	resultFile, auditLog, tryScript, policyPath        string
	policy                                             GatePolicy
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
		auditLog:   filepath.Join(dir, "logs", "steps.jsonl"),
		tryScript:  filepath.Join(dir, "control", "try.sh"),
		policyPath: filepath.Join(dir, "control", "gate.json"),
	}
	for _, d := range []string{
		f.checkout, f.material, f.output, f.convDir,
		filepath.Dir(f.resultFile), filepath.Dir(f.auditLog),
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		filepath.Join(f.checkout, "main.go"): "package main\n",
		filepath.Join(f.material, "pr.md"):   "PR 1\n",
		filepath.Join(f.output, "long.txt"):  "long output\n",
		filepath.Join(f.convDir, "step.txt"): "conv output\n",
		filepath.Join(dir, "secret.txt"):     "top-secret-token\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.policy = GatePolicy{
		RunID:       "run-1",
		CheckoutDir: f.checkout,
		MaterialDir: f.material,
		OutputDir:   f.output,
		ConvOutRoot: f.convRoot,
		TryScript:   f.tryScript,
		ResultFile:  f.resultFile,
		AuditLog:    f.auditLog,
		Form: workflow.FormSpec{
			Form:     workflow.FormSecurityReview,
			Version:  workflow.FormVersion,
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

func runGate(t *testing.T, policyPath, input string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := (Flow{}).Gate(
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
		b, err := json.Marshal(map[string]any{
			"hookEventName":         "PreToolUse",
			"conversationId":        convID,
			"artifactDirectoryPath": artDir,
			"toolCall": map[string]any{
				"name": "read_file",
				"args": map[string]any{"Path": path},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	allowed := []struct{ name, path, conv, art string }{
		{"checkout", filepath.Join(f.checkout, "main.go"), "conv-1", ""},
		{"real path", filepath.Join(realCheckout, "main.go"), "conv-1", ""},
		{"internal symlink", internalLink, "conv-1", ""},
		{"material", filepath.Join(f.material, "pr.md"), "conv-1", ""},
		{"output dir", filepath.Join(f.output, "long.txt"), "conv-1", ""},
		{
			"conv output", filepath.Join(f.convDir, "step.txt"),
			"conv-1", f.convDir,
		},
	}
	for _, tc := range allowed {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			in := readJSON(tc.path, tc.conv, tc.art)
			got, err := runGate(t, f.policyPath, in)
			if err != nil || got != `{"decision":"allow"}` {
				t.Errorf("got %q, err=%v; want allow", got, err)
			}
		})
	}

	missingConvSub := filepath.Join(f.convRoot, "conv-2")
	denied := []struct{ name, path, conv, art string }{
		{"relative path", "main.go", "conv-1", ""},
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
			got, err := runGate(t, f.policyPath, in)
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
	got, err := runGate(t, p2Path,
		readJSON(filepath.Join(f.dir, "secret.txt", "a"), "conv-1",
			filepath.Join(f.dir, "secret.txt", "conv-1")))
	if err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Errorf("broken roots got %q, %v", got, err)
	}
	p2.ConvOutRoot = filepath.Join(f.dir, "missing-brain")
	writePolicy(t, p2Path, p2)
	got, err = runGate(t, p2Path,
		readJSON(filepath.Join(p2.ConvOutRoot, "conv-1", "a"), "conv-1",
			filepath.Join(p2.ConvOutRoot, "conv-1")))
	if err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Errorf("missing brain root got %q, %v", got, err)
	}
}

func TestGateCommandsTasksHandInAndAudit(t *testing.T) {
	f := newGateFixture(t)

	cmdInput := `{"hookEventName":"PreToolUse","conversationId":"conv-1",` +
		`"toolCall":{"name":"run_command",` +
		`"args":{"CommandLine":"go test ./..."}}}`
	got, err := runGate(t, f.policyPath, cmdInput)
	wantCmd := `'` + f.tryScript + `' -- 'go test ./...'`
	if err != nil || !strings.Contains(got, `"decision":"allow"`) ||
		!strings.Contains(got, wantCmd) {
		t.Fatalf("command got %q, err=%v", got, err)
	}

	taskList := `{"hookEventName":"PreToolUse","conversationId":"conv-1",` +
		`"toolCall":{"name":"manage_task","args":{"Action":"list"}}}`
	if got, err := runGate(t, f.policyPath, taskList); err != nil ||
		got != `{"decision":"allow"}` {
		t.Fatalf("task list = %q, %v", got, err)
	}
	taskStatus := `{"hookEventName":"PreToolUse","conversationId":"conv-1",` +
		`"toolCall":{"name":"manage_task",` +
		`"args":{"Action":"status","TaskId":"task-1"}}}`
	if got, err := runGate(t, f.policyPath, taskStatus); err != nil ||
		got != `{"decision":"allow"}` {
		t.Fatalf("task status = %q, %v", got, err)
	}
	taskNoConv := `{"hookEventName":"PreToolUse",` +
		`"toolCall":{"name":"manage_task","args":{"Action":"list"}}}`
	if got, err := runGate(t, f.policyPath, taskNoConv); err != nil ||
		!strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("task without conv = %q, %v", got, err)
	}

	pOwned := f.policy
	pOwned.Conversation = "conv-1"
	pOwned.OwnedTasks = []string{"task-1"}
	ownedPath := filepath.Join(f.dir, "control", "owned.json")
	writePolicy(t, ownedPath, pOwned)
	if got, err := runGate(t, ownedPath, taskStatus); err != nil ||
		got != `{"decision":"allow"}` {
		t.Fatalf("owned task = %q, %v", got, err)
	}
	foreignTask := `{"hookEventName":"PreToolUse","conversationId":"conv-1",` +
		`"toolCall":{"name":"manage_task",` +
		`"args":{"Action":"kill","TaskId":"other"}}}`
	if got, err := runGate(t, ownedPath, foreignTask); err != nil ||
		!strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("foreign task = %q, %v", got, err)
	}

	validForm := `{"form":"zk security review","version":1,` +
		`"verdict":"nothing must change","must_change":[],"earlier":[],` +
		`"text":"**Round 1 security review (Gemini)**\n` +
		`**Nothing must change**\n\nNone"}`
	writeReq := func(path, content string) string {
		b, err := json.Marshal(map[string]any{
			"hookEventName": "PreToolUse",
			"toolCall": map[string]any{
				"name": "write_file",
				"args": map[string]any{"Path": path, "Content": content},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got, err := runGate(
		t, f.policyPath, writeReq(f.resultFile, `{}`),
	); err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("bad form hand-in = %q, %v", got, err)
	}
	if got, err := runGate(
		t, f.policyPath, writeReq(f.resultFile, validForm),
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
		got, err := runGate(t, f.policyPath, writeReq(target, validForm))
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
		t, f.policyPath, writeReq(f.resultFile, validForm),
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
		t, badResPath, writeReq(pBadRes.ResultFile, validForm),
	); err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("missing result parent = %q, %v", got, err)
	}
	pBadRes.ResultFile = filepath.Join(f.dir, "secret.txt", "result.json")
	writePolicy(t, badResPath, pBadRes)
	if got, err := runGate(
		t, badResPath, writeReq(pBadRes.ResultFile, validForm),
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
		t, badResPath, writeReq(pBadRes.ResultFile, validForm),
	); err != nil || !strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("non-searchable result dir = %q, %v", got, err)
	}

	// Unknown tool, malformed JSON, nil stdin, and > 1 MiB input.
	unknownTool := `{"hookEventName":"PreToolUse",` +
		`"toolCall":{"name":"edit_file","args":{}}}`
	if got, err := runGate(t, f.policyPath, unknownTool); err != nil ||
		!strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("unknown tool = %q, %v", got, err)
	}
	if got, err := runGate(t, f.policyPath, `{broken`); err != nil ||
		!strings.Contains(got, `"decision":"deny"`) {
		t.Fatalf("broken json = %q, %v", got, err)
	}
	var nilOut bytes.Buffer
	if err := (Flow{}).Gate(
		t.Context(), f.policyPath, nil, &nilOut,
	); err != nil || !strings.Contains(nilOut.String(), `"decision":"deny"`) {
		t.Fatalf("nil stdin = %q, %v", nilOut.String(), err)
	}
	huge := strings.Repeat("a", maxGateBytes+5)
	if got, err := runGate(t, f.policyPath, huge); err != nil ||
		!strings.Contains(got, "1 MiB") {
		t.Fatalf("oversized = %q, %v", got, err)
	}

	// Verify audit log permissions (0600) and no raw command/secret leaks.
	fi, err := os.Stat(f.auditLog)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("audit stat = %v, %v", fi, err)
	}
	auditBytes, err := os.ReadFile(f.auditLog)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(auditBytes), "go test ./...") ||
		strings.Contains(string(auditBytes), "top-secret-token") {
		t.Errorf("audit log leaked command or secret: %s", auditBytes)
	}

	// Exercise cleanAudit control-char scrubbing and truncation.
	rawAudit := "a\nb\tc\x00\u200b" + strings.Repeat("x", maxAuditChars)
	cleaned := cleanAudit(rawAudit)
	if len(cleaned) != maxAuditChars || strings.ContainsAny(cleaned, "\n\t\x00") {
		t.Errorf("cleanAudit unexpected: len=%d", len(cleaned))
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestGateFailClosedErrors(t *testing.T) {
	f := newGateFixture(t)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := (Flow{}).Gate(
		ctx, f.policyPath, strings.NewReader("{}"), io.Discard,
	); err == nil {
		t.Error("expected cancelled context error")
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
	big := bytes.Repeat([]byte(" "), maxGateBytes+2)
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
		err := (Flow{}).Gate(t.Context(), p, strings.NewReader("{}"), &out)
		if err == nil || out.Len() != 0 {
			t.Errorf("policy %q: err=%v, out=%q", p, err, out.String())
		}
	}

	for name, mut := range map[string]func(*GatePolicy){
		"empty run_id":   func(p *GatePolicy) { p.RunID = "" },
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
		if _, err := runGate(t, path, `{}`); err == nil {
			t.Errorf("invalid policy %s unexpectedly succeeded", name)
		}
	}

	if err := (Flow{}).Gate(
		t.Context(), f.policyPath, errReader{}, io.Discard,
	); err == nil {
		t.Error("expected stdin read error")
	}

	validRead := `{"hookEventName":"PreToolUse","toolCall":{"name":"read_file",` +
		`"args":{"Path":"` + filepath.Join(f.checkout, "main.go") + `"}}}`

	auditCases := map[string]string{
		"missing dir": filepath.Join(f.dir, "missing-logs", "steps.jsonl"),
	}
	symAudit := filepath.Join(f.dir, "logs", "sym.jsonl")
	if err := os.Symlink(
		filepath.Join(f.dir, "secret.txt"), symAudit,
	); err != nil {
		t.Fatal(err)
	}
	auditCases["symlink"] = symAudit

	roAudit := filepath.Join(f.dir, "logs", "ro.jsonl")
	if err := os.WriteFile(roAudit, nil, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roAudit, 0o600) })
	auditCases["readonly file"] = roAudit

	noSearchAuditDir := filepath.Join(f.dir, "nosearch-logs")
	if err := os.Mkdir(noSearchAuditDir, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(noSearchAuditDir, 0o700) })
	auditCases["nosearch dir"] = filepath.Join(noSearchAuditDir, "steps.jsonl")

	for name, auditPath := range auditCases {
		p := f.policy
		p.AuditLog = auditPath
		path := filepath.Join(f.dir, "control", "audit-"+name+".json")
		writePolicy(t, path, p)
		out, err := runGate(t, path, validRead)
		if err == nil || out != "" {
			t.Errorf("audit failure %s: err=%v, out=%q", name, err, out)
		}
	}
}
