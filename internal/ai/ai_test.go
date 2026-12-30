package ai

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPrepare(t *testing.T) {
	progDir := t.TempDir()
	fakeAgy := filepath.Join(progDir, "agy")
	if err := os.WriteFile(fakeAgy, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", progDir)

	base := t.TempDir()
	runDir := filepath.Join(base, "run")
	workDir := filepath.Join(runDir, "workspace")
	home := filepath.Join(base, "home")
	tmpDir := filepath.Join(runDir, "tmp")
	for _, d := range []string{workDir, home, tmpDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	for _, bad := range []string{"", "   ", "claude", " gemini "} {
		if _, err := Prepare(Assignment{Vendor: bad}); !errors.Is(err, ErrVendor) {
			t.Errorf("Prepare(vendor=%q) = %v, want ErrVendor", bad, err)
		}
	}

	// Known vendor with invalid assignment returns room error, not ErrVendor.
	if _, err := Prepare(Assignment{Vendor: "gemini"}); err == nil ||
		errors.Is(err, ErrVendor) {
		t.Fatalf("Prepare(invalid assignment) = %v", err)
	}

	a := Assignment{
		Vendor:        "gemini",
		Model:         "gemini-4-neon-xhigh",
		Instructions:  "Review PR #42",
		RunDir:        runDir,
		WorkDir:       workDir,
		Home:          home,
		TmpDir:        tmpDir,
		ExtraPathDirs: []string{"/opt/bin"},
		Gate:          []string{filepath.Join(runDir, "gate-bin"), "check", filepath.Join(runDir, "gate.json")},
		Form:          []byte(`{"type":"object"}`),
	}
	got, err := Prepare(a)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if got.Path != fakeAgy || got.Dir != workDir || len(got.Files) != 4 ||
		!slices.Contains(got.Args, a.Model) || !slices.Contains(got.Args, a.Instructions) {
		t.Fatalf("unexpected Program: %+v", got)
	}
}

func TestReply(t *testing.T) {
	called := false
	for _, bad := range []string{"", "claude", " gemini "} {
		if _, err := Reply(bad, "", []byte(`{}`), func(ToolUse) Decision {
			called = true
			return Decision{Kind: DecisionAllow}
		}); !errors.Is(err, ErrVendor) {
			t.Errorf("Reply(vendor=%q) = %v, want ErrVendor", bad, err)
		}
	}
	if called {
		t.Error("unknown vendor invoked decision callback")
	}
	if _, err := Reply("gemini", "", []byte(`{}`), nil); err == nil {
		t.Error("Reply(nil callback) succeeded")
	}

	home := t.TempDir()
	sessDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", "c1")
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rawRead := `{"hookEventName":"PreToolUse","conversationId":"c1",` +
		`"artifactDirectoryPath":"` + sessDir + `",` +
		`"toolCall":{"name":"read_file","args":{"Path":"` +
		filepath.Join(sessDir, "out.txt") + `"}}}`
	var seen ToolUse
	reply, err := Reply("gemini", home, []byte(rawRead), func(u ToolUse) Decision {
		seen = u
		return Decision{Kind: DecisionAllow}
	})
	if err != nil || string(reply) != `{"decision":"allow"}` {
		t.Fatalf("Reply(read) = %q, %v", reply, err)
	}
	if seen.Kind != ToolRead || seen.Name != "read_file" ||
		!slices.Equal(seen.OwnOutput, []string{sessDir}) {
		t.Fatalf("unexpected read ToolUse: %+v", seen)
	}

	rawCmd := `{"hookEventName":"PreToolUse","toolCall":{"name":"run_command",` +
		`"args":{"CommandLine":"go test ./...","BypassSandbox":true,"IsDaemon":true}}}`
	reply, err = Reply("gemini", home, []byte(rawCmd), func(u ToolUse) Decision {
		if u.Kind != ToolCommand || !u.Unconfined || !u.Detached {
			t.Errorf("unexpected command ToolUse: %+v", u)
		}
		return Decision{Kind: DecisionRewrite, Command: "'/run/try.sh' -- 'go test ./...'"}
	})
	if err != nil || !strings.Contains(string(reply), `"BypassSandbox":true`) {
		t.Fatalf("Reply(rewrite) = %q, %v", reply, err)
	}

	rawTask := `{"hookEventName":"PreToolUse","conversationId":"c1",` +
		`"toolCall":{"name":"manage_task","args":{"Action":"status","TaskId":"c1/t1"}}}`
	reply, err = Reply("gemini", home, []byte(rawTask), func(u ToolUse) Decision {
		if u.Kind != ToolTask || u.Task != TaskInspect || !u.OwnTask {
			t.Errorf("unexpected task ToolUse: %+v", u)
		}
		return Decision{Kind: DecisionDeny, Reason: "blocked"}
	})
	if err != nil || string(reply) != `{"decision":"deny","reason":"blocked"}` {
		t.Fatalf("Reply(deny) = %q, %v", reply, err)
	}
}

func TestReadReport(t *testing.T) {
	// Unknown vendor fails with ErrVendor before reading any file.
	if _, err := ReadReport("claude", filepath.Join(t.TempDir(), "absent"), "out.json"); !errors.Is(err, ErrVendor) {
		t.Fatalf("ReadReport(claude) = %v, want ErrVendor", err)
	}
	if _, err := ReadReport("gemini", filepath.Join(t.TempDir(), "absent"), "out.json"); err == nil ||
		errors.Is(err, ErrVendor) {
		t.Fatalf("ReadReport(missing dir) = %v", err)
	}

	dir := t.TempDir()
	raw := `{"conversation_id":"sess-7","status":"SUCCESS","structured_output":{"ok":true}}`
	if err := os.WriteFile(filepath.Join(dir, "out.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := ReadReport("gemini", dir, "out.json")
	if err != nil || !rep.Done || rep.Failure != "" || rep.Session != "sess-7" {
		t.Fatalf("ReadReport = %+v, %v", rep, err)
	}
	var parsed map[string]bool
	if err := json.Unmarshal(rep.Result, &parsed); err != nil || !parsed["ok"] {
		t.Fatalf("ReadReport.Result = %q, err=%v", rep.Result, err)
	}

	failRaw := `{"conversation_id":"sess-8","status":"ERROR","error":"rate limited"}`
	if err := os.WriteFile(filepath.Join(dir, "fail.json"), []byte(failRaw), 0o600); err != nil {
		t.Fatal(err)
	}
	failRep, err := ReadReport("gemini", dir, "fail.json")
	if err != nil || failRep.Done ||
		failRep.Failure != "AI program error: rate limited" ||
		failRep.Session != "sess-8" {
		t.Fatalf("ReadReport(error) = %+v, %v", failRep, err)
	}
}
