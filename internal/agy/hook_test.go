package agy

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestQuoteAndRewrite(t *testing.T) {
	got, err := QuotePOSIX("echo 'hi' $(id)")
	if err != nil || got != `'echo '\''hi'\'' $(id)'` {
		t.Fatalf("QuotePOSIX = %q, %v", got, err)
	}
	if _, err := QuotePOSIX("a\x00b"); err == nil {
		t.Error("expected NUL error")
	}

	rewritten, err := RewriteCommand("/run/try.sh", "go test './...'")
	want := `'/run/try.sh' -- 'go test '\''./...'\'''`
	if err != nil || rewritten != want {
		t.Fatalf("RewriteCommand = %q, %v; want %q", rewritten, err, want)
	}
	for _, bad := range [][2]string{
		{"try.sh", "ls"},
		{"/run/try.sh\n", "ls"},
		{"/run/try.sh", "  "},
		{"/run/try.sh", "ls\x00"},
	} {
		if _, err := RewriteCommand(bad[0], bad[1]); err == nil {
			t.Errorf("RewriteCommand(%q, %q) unexpectedly passed",
				bad[0], bad[1])
		}
	}
}

func TestDecodeRequestValid(t *testing.T) {
	cases := map[string]struct {
		raw   string
		check func(*testing.T, HookRequest)
	}{
		"read_file": {
			raw: `{"conversationId":"c1","workspacePaths":["/w"],` +
				`"transcriptPath":"/t","artifactDirectoryPath":"/a",` +
				`"modelName":"m","lastUserInput":"u",` +
				`"hookEventName":"PreToolUse","cwd":"/w","stepIdx":2,` +
				`"toolCall":{"id":"id1","name":"read_file",` +
				`"args":{"Path":"/w/a.go","StartLine":1,` +
				`"EndLine":5,"ByteOffset":0}}}`,
			check: func(t *testing.T, r HookRequest) {
				t.Helper()
				if r.ToolName != ToolReadFile || r.Path != "/w/a.go" ||
					r.StepIdx != 2 || r.ConversationID != "c1" {
					t.Errorf("unexpected read request: %+v", r)
				}
			},
		},
		"run_command": {
			raw: `{"hookEventName":"PreToolUse","toolCall":{"name":` +
				`"run_command","args":{"CommandLine":"go test ./...",` +
				`"WaitMsBeforeAsync":5000,"toolSummary":"tests",` +
				`"BypassSandbox":true,"IsDaemon":true,` +
				`"NotificationTimeoutSeconds":30}}}`,
			check: func(t *testing.T, r HookRequest) {
				t.Helper()
				if r.ToolName != ToolRunCommand ||
					r.CommandLine != "go test ./..." ||
					!r.BypassSandbox || !r.IsDaemon {
					t.Errorf("unexpected command request: %+v", r)
				}
			},
		},
		"manage_task": {
			raw: `{"hookEventName":"PreToolUse","toolCall":{"name":` +
				`"manage_task","args":{"Action":"status",` +
				`"TaskId":"t1","Input":""}}}`,
			check: func(t *testing.T, r HookRequest) {
				t.Helper()
				if r.ToolName != ToolManageTask ||
					r.TaskAction != "status" || r.TaskID != "t1" {
					t.Errorf("unexpected task request: %+v", r)
				}
			},
		},
		"write_file": {
			raw: `{"hookEventName":"PreToolUse","toolCall":{"name":` +
				`"write_file","args":{"Path":"/run/result.json",` +
				`"Content":"{}","Overwrite":true,"Append":false,` +
				`"ArtifactMetadata":{"UserFacing":true}}}}`,
			check: func(t *testing.T, r HookRequest) {
				t.Helper()
				if r.ToolName != ToolWriteFile ||
					r.Path != "/run/result.json" || r.Content != "{}" ||
					!r.Overwrite || !r.HasArtifactMetadata {
					t.Errorf("unexpected write request: %+v", r)
				}
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			req, err := DecodeRequest([]byte(tc.raw))
			if err != nil {
				t.Fatalf("DecodeRequest failed: %v", err)
			}
			tc.check(t, req)
		})
	}
}

func TestDecodeRequestInvalid(t *testing.T) {
	deepObj := strings.Repeat(`{"a":`, 70) + `1` + strings.Repeat(`}`, 70)
	deepArr := `{"a":` + strings.Repeat(`[`, 70) + `1` +
		strings.Repeat(`]`, 70) + `}`
	pre := `{"hookEventName":"PreToolUse","toolCall":`
	cases := map[string]struct {
		raw      string
		wantTool string
	}{
		"empty":         {raw: ``},
		"non-object":    {raw: `[]`},
		"truncated":     {raw: `{"hookEventName":`},
		"bad key":       {raw: `{1:2}`},
		"bad array":     {raw: `{"workspacePaths":[bad]}`},
		"deep object":   {raw: deepObj},
		"deep array":    {raw: deepArr},
		"trailing":      {raw: `{"hookEventName":"PreToolUse"}{}`},
		"dup key":       {raw: `{"hookEventName":"PreToolUse","hookEventName":"x"}`},
		"unknown top":   {raw: `{"hookEventName":"PreToolUse","extra":1}`},
		"null field":    {raw: `{"hookEventName":"PreToolUse","cwd":null}`},
		"wrong event":   {raw: `{"hookEventName":"PostToolUse"}`},
		"negative step": {raw: `{"hookEventName":"PreToolUse","stepIdx":-1}`},
		"missing tc":    {raw: `{"hookEventName":"PreToolUse"}`},
		"bad tc":        {raw: pre + `{"extra":1}}`},
		"empty tc name": {raw: pre + `{"name":"","args":{}}}`},
		"missing args": {
			raw: pre + `{"name":"read_file"}}`, wantTool: "read_file",
		},
		"read bad key": {
			raw:      pre + `{"name":"read_file","args":{"path":"/a"}}}`,
			wantTool: "read_file",
		},
		"read empty": {
			raw:      pre + `{"name":"read_file","args":{"Path":" "}}}`,
			wantTool: "read_file",
		},
		"cmd bad key": {
			raw:      pre + `{"name":"run_command","args":{"commandline":"ls"}}}`,
			wantTool: "run_command",
		},
		"cmd empty": {
			raw:      pre + `{"name":"run_command","args":{"CommandLine":""}}}`,
			wantTool: "run_command",
		},
		"task bad key": {
			raw:      pre + `{"name":"manage_task","args":{"X":1}}}`,
			wantTool: "manage_task",
		},
		"task empty": {
			raw:      pre + `{"name":"manage_task","args":{"Action":""}}}`,
			wantTool: "manage_task",
		},
		"write bad key": {
			raw:      pre + `{"name":"write_file","args":{"X":1}}}`,
			wantTool: "write_file",
		},
		"write empty": {
			raw:      pre + `{"name":"write_file","args":{"Path":"","Content":""}}}`,
			wantTool: "write_file",
		},
		"write no body": {
			raw:      pre + `{"name":"write_file","args":{"Path":"/a"}}}`,
			wantTool: "write_file",
		},
		"unknown tool": {
			raw:      pre + `{"name":"edit_file","args":{"Path":"/a"}}}`,
			wantTool: "edit_file",
		},
		"unknown badarg": {
			raw:      pre + `{"name":"edit_file","args":[]}}`,
			wantTool: "edit_file",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			req, err := DecodeRequest([]byte(tc.raw))
			if err == nil {
				t.Fatalf("case %s unexpectedly passed", name)
			}
			if tc.wantTool != "" && req.ToolName != tc.wantTool {
				t.Errorf("ToolName = %q, want %q", req.ToolName, tc.wantTool)
			}
		})
	}
}

// TestVerifyResponseFocused covers SPA-283 §9 focused checks: bare allow, {},
// invalid JSON, empty or changed rewrite, added args, and false read claim.
func TestVerifyResponseFocused(t *testing.T) {
	cmdReq := HookRequest{
		ToolName: ToolRunCommand, CommandLine: "go test ./... && go vet ./...",
	}
	readReq := HookRequest{ToolName: ToolReadFile, Path: "/checkout/a.go"}
	rewriteSpec := ResponseSpec{Kind: ResponseRewrite, TryScript: "/run/try.sh"}

	validCmd, err := BuildResponse(cmdReq, rewriteSpec)
	if err != nil {
		t.Fatalf("BuildResponse rewrite failed: %v", err)
	}
	var parsed struct {
		Decision  string            `json:"decision"`
		Overwrite map[string]string `json:"overwrite"`
	}
	if err := json.Unmarshal(validCmd, &parsed); err != nil {
		t.Fatal(err)
	}
	wantCmd := `'/run/try.sh' -- 'go test ./... && go vet ./...'`
	if parsed.Decision != "allow" || parsed.Overwrite["CommandLine"] != wantCmd {
		t.Fatalf("got %+v, want allow with %q", parsed, wantCmd)
	}

	if _, err := BuildResponse(
		readReq, ResponseSpec{Kind: ResponseAllow},
	); err != nil {
		t.Fatalf("BuildResponse allow failed: %v", err)
	}
	if _, err := BuildDeny("forbidden"); err != nil {
		t.Fatalf("BuildDeny failed: %v", err)
	}

	if _, err := BuildResponse(
		cmdReq, ResponseSpec{Kind: ResponseRewrite, TryScript: "rel"},
	); err == nil {
		t.Error("expected error for relative TryScript")
	}
	if _, err := BuildResponse(
		readReq, ResponseSpec{Kind: ResponseKind("ask")},
	); err == nil {
		t.Error("expected error for unknown response kind")
	}

	bad := map[string]struct {
		req  HookRequest
		spec ResponseSpec
		raw  string
	}{
		"bare allow on command": {
			req: cmdReq, spec: rewriteSpec, raw: `{"decision":"allow"}`,
		},
		"empty object": {
			req: cmdReq, spec: rewriteSpec, raw: `{}`,
		},
		"invalid json": {
			req: cmdReq, spec: rewriteSpec, raw: `{invalid`,
		},
		"empty rewrite": {
			req: cmdReq, spec: rewriteSpec,
			raw: `{"decision":"allow","overwrite":{"CommandLine":""}}`,
		},
		"empty overwrite object": {
			req: cmdReq, spec: rewriteSpec,
			raw: `{"decision":"allow","overwrite":{}}`,
		},
		"wrong runner path": {
			req: cmdReq, spec: rewriteSpec,
			raw: `{"decision":"allow","overwrite":` +
				`{"CommandLine":"'/other/try.sh' -- 'go test ./...'"}}`,
		},
		"changed command rewrite": {
			req: cmdReq, spec: rewriteSpec,
			raw: `{"decision":"allow","overwrite":` +
				`{"CommandLine":"'/run/try.sh' -- 'rm -rf /'"}}`,
		},
		"added runner argument": {
			req: cmdReq, spec: rewriteSpec,
			raw: `{"decision":"allow","overwrite":` +
				`{"CommandLine":"'/run/try.sh' --flag -- 'go test ./...'"}}`,
		},
		"extra overwrite key": {
			req: cmdReq, spec: rewriteSpec,
			raw: `{"decision":"allow","overwrite":` +
				`{"CommandLine":"` + wantCmd + `","BypassSandbox":true}}`,
		},
		"false read claim for command": {
			req: cmdReq, spec: ResponseSpec{Kind: ResponseAllow},
			raw: `{"decision":"allow"}`,
		},
		"permission prompt ask": {
			req: readReq, spec: ResponseSpec{Kind: ResponseAllow},
			raw: `{"decision":"ask","reason":"prompt"}`,
		},
		"legacy allowTool key": {
			req: readReq, spec: ResponseSpec{Kind: ResponseAllow},
			raw: `{"decision":"allow","allowTool":true}`,
		},
		"deny without reason": {
			req: readReq, spec: ResponseSpec{Kind: ResponseDeny},
			raw: `{"decision":"deny"}`,
		},
		"deny with overwrite": {
			req: readReq, spec: ResponseSpec{Kind: ResponseDeny},
			raw: `{"decision":"deny","reason":"no",` +
				`"overwrite":{"CommandLine":"x"}}`,
		},
		"allow with overwrite": {
			req: readReq, spec: ResponseSpec{Kind: ResponseAllow},
			raw: `{"decision":"allow","overwrite":{"Path":"/x"}}`,
		},
		"allow unknown tool": {
			req:  HookRequest{ToolName: "edit_file"},
			spec: ResponseSpec{Kind: ResponseAllow},
			raw:  `{"decision":"allow"}`,
		},
		"rewrite non-command": {
			req: readReq, spec: rewriteSpec,
			raw: `{"decision":"allow","overwrite":` +
				`{"CommandLine":"'/run/try.sh' -- 'ls'"}}`,
		},
		"rewrite bad spec": {
			req:  cmdReq,
			spec: ResponseSpec{Kind: ResponseRewrite, TryScript: "rel"},
			raw:  `{"decision":"allow","overwrite":{"CommandLine":"x"}}`,
		},
		"unknown spec kind": {
			req: readReq, spec: ResponseSpec{Kind: ResponseKind("other")},
			raw: `{"decision":"allow"}`,
		},
	}
	for name, tc := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := VerifyResponse(
				tc.req, tc.spec, []byte(tc.raw),
			); err == nil {
				t.Errorf("VerifyResponse(%s) accepted %s", name, tc.raw)
			}
		})
	}
}

func TestRenderHookAndWrapperBehavior(t *testing.T) {
	if _, err := RenderHook(
		HookConfig{ZKPath: "rel", PolicyPath: "/p"},
	); err == nil {
		t.Error("expected error for relative zk path")
	}
	if _, err := RenderHook(
		HookConfig{ZKPath: "/zk", PolicyPath: "rel"},
	); err == nil {
		t.Error("expected error for relative policy path")
	}

	const wantRefusal = `{"decision":"deny",` +
		`"reason":"zk gate failed to evaluate this tool request"}`

	runHook := func(
		t *testing.T, helperPath, stdin string,
	) (string, time.Duration) {
		t.Helper()
		dir := t.TempDir()
		policyPath := filepath.Join(dir, "gate.json")
		script, err := RenderHook(HookConfig{
			ZKPath: helperPath, PolicyPath: policyPath,
		})
		if err != nil {
			t.Fatal(err)
		}
		hookPath := filepath.Join(dir, "hook.sh")
		if err := os.WriteFile(hookPath, script, 0o700); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		cmd := exec.CommandContext(t.Context(), hookPath)
		cmd.Stdin = strings.NewReader(stdin)
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			t.Fatalf("hook exited non-zero: %v (stdout=%q)", err, out.String())
		}
		return strings.TrimSpace(out.String()), time.Since(start)
	}

	t.Run("passing helper", func(t *testing.T) {
		t.Parallel()
		helper := filepath.Join(t.TempDir(), "zk")
		src := "#!/bin/sh\ncat >/dev/null\n" +
			"printf '%s\\n' '{\"decision\":\"allow\"}'\n"
		if err := os.WriteFile(helper, []byte(src), 0o700); err != nil {
			t.Fatal(err)
		}
		got, _ := runHook(t, helper, `{"hello":"world"}`)
		if got != `{"decision":"allow"}` {
			t.Errorf("got %q, want allow", got)
		}
	})

	t.Run("missing helper", func(t *testing.T) {
		t.Parallel()
		got, _ := runHook(t, filepath.Join(t.TempDir(), "missing-zk"), `{}`)
		if got != wantRefusal {
			t.Errorf("got %q, want %q", got, wantRefusal)
		}
	})

	t.Run("failing helper after partial allow", func(t *testing.T) {
		t.Parallel()
		helper := filepath.Join(t.TempDir(), "zk")
		src := "#!/bin/sh\n" +
			"printf '%s\\n' '{\"decision\":\"allow\"}'\nexit 2\n"
		if err := os.WriteFile(helper, []byte(src), 0o700); err != nil {
			t.Fatal(err)
		}
		got, _ := runHook(t, helper, `{}`)
		if got != wantRefusal {
			t.Errorf("got %q, want %q", got, wantRefusal)
		}
	})

	t.Run("empty output helper", func(t *testing.T) {
		t.Parallel()
		helper := filepath.Join(t.TempDir(), "zk")
		src := "#!/bin/sh\nprintf '   \\n'\nexit 0\n"
		if err := os.WriteFile(helper, []byte(src), 0o700); err != nil {
			t.Fatal(err)
		}
		got, _ := runHook(t, helper, `{}`)
		if got != wantRefusal {
			t.Errorf("got %q, want %q", got, wantRefusal)
		}
	})

	t.Run("stalled helper terminated within 10s", func(t *testing.T) {
		t.Parallel()
		helper := filepath.Join(t.TempDir(), "zk")
		src := "#!/bin/sh\nexec sleep 60\n"
		if err := os.WriteFile(helper, []byte(src), 0o700); err != nil {
			t.Fatal(err)
		}
		got, elapsed := runHook(t, helper, `{}`)
		if got != wantRefusal {
			t.Errorf("got %q, want %q", got, wantRefusal)
		}
		if elapsed > 12*time.Second {
			t.Errorf("hook took %v, exceeded 10s deadline", elapsed)
		}
	})
}
