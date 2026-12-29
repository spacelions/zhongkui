package agy

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/ai"
	"github.com/spacelions/zhongkui/internal/testutil"
)

func TestRewriteCommand(t *testing.T) {
	rewritten, err := rewriteCommand("/run/try.sh", "go test './...'")
	want := `'/run/try.sh' -- 'go test '\''./...'\'''`
	if err != nil || rewritten != want {
		t.Fatalf("rewriteCommand = %q, %v; want %q", rewritten, err, want)
	}
	for _, bad := range [][2]string{
		{"try.sh", "ls"},
		{"/run/try.sh\n", "ls"},
		{"/run/try.sh", "  "},
		{"/run/try.sh", "ls\x00"},
	} {
		if _, err := rewriteCommand(bad[0], bad[1]); err == nil {
			t.Errorf("rewriteCommand(%q, %q) unexpectedly passed",
				bad[0], bad[1])
		}
	}
}

func TestDecodeRequestValid(t *testing.T) {
	client := New()
	cases := map[string]struct {
		raw   string
		check func(*testing.T, ai.HookRequest)
	}{
		"read_file": {
			raw: `{"conversationId":"c1","workspacePaths":["/w"],` +
				`"transcriptPath":"/t","artifactDirectoryPath":"/a",` +
				`"modelName":"m","lastUserInput":"u",` +
				`"hookEventName":"PreToolUse","cwd":"/w","stepIdx":2,` +
				`"toolCall":{"id":"id1","name":"read_file",` +
				`"args":{"Path":"/w/a.go","StartLine":1,` +
				`"EndLine":5,"ByteOffset":0}}}`,
			check: func(t *testing.T, r ai.HookRequest) {
				t.Helper()
				if r.Tool != ai.HookToolRead || r.ToolName != ToolReadFile ||
					r.Path != "/w/a.go" || r.ConversationID != "c1" ||
					r.ArtifactDirectoryPath != "/a" {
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
			check: func(t *testing.T, r ai.HookRequest) {
				t.Helper()
				if r.Tool != ai.HookToolCommand ||
					r.ToolName != ToolRunCommand ||
					r.CommandLine != "go test ./..." ||
					!r.BypassSandbox || !r.IsDaemon {
					t.Errorf("unexpected command request: %+v", r)
				}
			},
		},
		"manage_task": {
			raw: `{"hookEventName":"PreToolUse","toolCall":{"name":` +
				`"manage_task","args":{"Action":"status",` +
				`"TaskId":"conv-1/task-1","Input":""}}}`,
			check: func(t *testing.T, r ai.HookRequest) {
				t.Helper()
				if r.Tool != ai.HookToolTask || r.ToolName != ToolManageTask ||
					r.TaskAction != "status" || r.TaskID != "conv-1/task-1" {
					t.Errorf("unexpected task request: %+v", r)
				}
			},
		},
		"write_file": {
			raw: `{"hookEventName":"PreToolUse","toolCall":{"name":` +
				`"write_file","args":{"Path":"/run/result.json",` +
				`"Content":"{}","Overwrite":true,"Append":false,` +
				`"ArtifactMetadata":{"UserFacing":true}}}}`,
			check: func(t *testing.T, r ai.HookRequest) {
				t.Helper()
				if r.Tool != ai.HookToolWrite || r.ToolName != ToolWriteFile ||
					r.Path != "/run/result.json" || r.Content != "{}" ||
					!r.HasArtifactMetadata {
					t.Errorf("unexpected write request: %+v", r)
				}
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			req, err := client.DecodeHookRequest([]byte(tc.raw))
			if err != nil {
				t.Fatalf("DecodeHookRequest failed: %v", err)
			}
			tc.check(t, req)
		})
	}
}

func TestDecodeRequestInvalid(t *testing.T) {
	client := New()
	pre := `{"hookEventName":"PreToolUse","toolCall":`
	cases := map[string]struct {
		raw      string
		wantTool string
	}{
		"oversized":     {raw: strings.Repeat("a", ai.MaxHookBytes+1)},
		"empty":         {raw: ``},
		"non-object":    {raw: `[]`},
		"truncated":     {raw: `{"hookEventName":`},
		"trailing":      {raw: `{"hookEventName":"PreToolUse"}{}`},
		"unknown top":   {raw: `{"hookEventName":"PreToolUse","extra":1}`},
		"wrong event":   {raw: `{"hookEventName":"PostToolUse"}`},
		"negative step": {raw: `{"hookEventName":"PreToolUse","stepIdx":-1}`},
		"missing tc":    {raw: `{"hookEventName":"PreToolUse"}`},
		"null tc":       {raw: `{"hookEventName":"PreToolUse","toolCall":null}`},
		"bad tc":        {raw: pre + `{"extra":1}}`},
		"empty tc name": {raw: pre + `{"name":"","args":{}}}`},
		"missing args": {
			raw: pre + `{"name":"read_file"}}`, wantTool: "read_file",
		},
		"null args": {
			raw: pre + `{"name":"read_file","args":null}}`, wantTool: "read_file",
		},
		"read unknown key": {
			raw:      pre + `{"name":"read_file","args":{"Extra":1}}}`,
			wantTool: "read_file",
		},
		"read non-object args": {
			raw:      pre + `{"name":"read_file","args":[]}}`,
			wantTool: "read_file",
		},
		"read bad type": {
			raw:      pre + `{"name":"read_file","args":{"Path":123}}}`,
			wantTool: "read_file",
		},
		"read repeated Path": {
			raw: pre + `{"name":"read_file","args":` +
				`{"Path":"/checkout/a.go","Path":"/etc/passwd"}}}`,
			wantTool: "read_file",
		},
		"read Path and path": {
			raw: pre + `{"name":"read_file","args":` +
				`{"Path":"/checkout/a.go","path":"/etc/passwd"}}}`,
			wantTool: "read_file",
		},
		"read lowercase path": {
			raw:      pre + `{"name":"read_file","args":{"path":"/checkout/a.go"}}}`,
			wantTool: "read_file",
		},
		"read empty": {
			raw:      pre + `{"name":"read_file","args":{"Path":" "}}}`,
			wantTool: "read_file",
		},
		"cmd unknown key": {
			raw:      pre + `{"name":"run_command","args":{"Extra":1}}}`,
			wantTool: "run_command",
		},
		"cmd repeated CommandLine": {
			raw: pre + `{"name":"run_command","args":` +
				`{"CommandLine":"ls","CommandLine":"rm -rf /"}}}`,
			wantTool: "run_command",
		},
		"cmd case mismatch": {
			raw: pre + `{"name":"run_command","args":` +
				`{"CommandLine":"ls","bypassSandbox":true}}}`,
			wantTool: "run_command",
		},
		"cmd empty": {
			raw:      pre + `{"name":"run_command","args":{"CommandLine":""}}}`,
			wantTool: "run_command",
		},
		"task unknown key": {
			raw:      pre + `{"name":"manage_task","args":{"X":1}}}`,
			wantTool: "manage_task",
		},
		"task case mismatch": {
			raw:      pre + `{"name":"manage_task","args":{"action":"list"}}}`,
			wantTool: "manage_task",
		},
		"task empty": {
			raw:      pre + `{"name":"manage_task","args":{"Action":""}}}`,
			wantTool: "manage_task",
		},
		"write unknown key": {
			raw:      pre + `{"name":"write_file","args":{"X":1}}}`,
			wantTool: "write_file",
		},
		"write repeated Path": {
			raw: pre + `{"name":"write_file","args":` +
				`{"Path":"/run/result.json","Path":"/tmp/pwn","Content":"{}"}}}`,
			wantTool: "write_file",
		},
		"write Path and path": {
			raw: pre + `{"name":"write_file","args":` +
				`{"Path":"/run/result.json","path":"/tmp/pwn","Content":"{}"}}}`,
			wantTool: "write_file",
		},
		"write repeated Content": {
			raw: pre + `{"name":"write_file","args":` +
				`{"Path":"/run/result.json","Content":"ok","Content":"bad"}}}`,
			wantTool: "write_file",
		},
		"write Content and content": {
			raw: pre + `{"name":"write_file","args":` +
				`{"Path":"/run/result.json","Content":"ok","content":"bad"}}}`,
			wantTool: "write_file",
		},
		"write empty path": {
			raw:      pre + `{"name":"write_file","args":{"Path":"","Content":""}}}`,
			wantTool: "write_file",
		},
		"write no content": {
			raw:      pre + `{"name":"write_file","args":{"Path":"/a"}}}`,
			wantTool: "write_file",
		},
		"write null content": {
			raw:      pre + `{"name":"write_file","args":{"Path":"/a","Content":null}}}`,
			wantTool: "write_file",
		},
		"unknown tool": {
			raw:      pre + `{"name":"edit_file","args":{"Path":"/a"}}}`,
			wantTool: "edit_file",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			req, err := client.DecodeHookRequest([]byte(tc.raw))
			if err == nil {
				t.Fatalf("case %s unexpectedly passed", name)
			}
			if req.Tool != ai.HookToolOther {
				t.Errorf("Tool = %q, want HookToolOther", req.Tool)
			}
			if tc.wantTool != "" && req.ToolName != tc.wantTool {
				t.Errorf("ToolName = %q, want %q", req.ToolName, tc.wantTool)
			}
		})
	}

	for name, raw := range map[string]string{
		"bad key token": `{1:2}`,
		"bad value":     `{"Path":}`,
	} {
		t.Run("exact_keys_"+name, func(t *testing.T) {
			if err := checkExactObjectKeys([]byte(raw), readFileKeys); err == nil {
				t.Errorf("checkExactObjectKeys(%s) unexpectedly passed", name)
			}
		})
	}
}

func TestBuildResponse(t *testing.T) {
	client := New()
	cmdReq := ai.HookRequest{
		Tool:        ai.HookToolCommand,
		ToolName:    ToolRunCommand,
		CommandLine: "go test ./... && go vet ./... > /dev/null",
	}
	rewriteSpec := ai.ResponseSpec{
		Kind: ai.ResponseRewrite, TryScript: "/run/try.sh",
	}

	validCmd, err := client.BuildHookResponse(cmdReq, rewriteSpec)
	if err != nil {
		t.Fatalf("BuildHookResponse rewrite failed: %v", err)
	}
	// SetEscapeHTML(false) keeps && and > literal in the wire JSON.
	if strings.Contains(string(validCmd), `\u0026`) ||
		strings.Contains(string(validCmd), `\u003e`) {
		t.Errorf("BuildHookResponse escaped HTML characters: %s", validCmd)
	}
	var parsed struct {
		Decision  string `json:"decision"`
		Overwrite struct {
			CommandLine   string `json:"CommandLine"`
			BypassSandbox *bool  `json:"BypassSandbox"`
		} `json:"overwrite"`
	}
	if err := json.Unmarshal(validCmd, &parsed); err != nil {
		t.Fatal(err)
	}
	wantCmd := `'/run/try.sh' -- 'go test ./... && go vet ./... > /dev/null'`
	if parsed.Decision != "allow" ||
		parsed.Overwrite.CommandLine != wantCmd ||
		parsed.Overwrite.BypassSandbox == nil ||
		!*parsed.Overwrite.BypassSandbox {
		t.Fatalf("got %s, want allow with CommandLine=%q and BypassSandbox=true",
			validCmd, wantCmd)
	}

	for _, tool := range []struct {
		kind ai.HookTool
		name string
	}{
		{ai.HookToolRead, ToolReadFile},
		{ai.HookToolTask, ToolManageTask},
		{ai.HookToolWrite, ToolWriteFile},
	} {
		got, err := client.BuildHookResponse(
			ai.HookRequest{Tool: tool.kind, ToolName: tool.name},
			ai.ResponseSpec{Kind: ai.ResponseAllow},
		)
		if err != nil || string(got) != `{"decision":"allow"}` {
			t.Errorf("allow %s = %q, %v", tool.name, got, err)
		}
	}

	denied, err := client.BuildHookResponse(
		ai.HookRequest{},
		ai.ResponseSpec{Kind: ai.ResponseDeny, Reason: "forbidden"},
	)
	if err != nil ||
		string(denied) != `{"decision":"deny","reason":"forbidden"}` {
		t.Fatalf("deny = %q, %v", denied, err)
	}

	badCases := map[string]struct {
		req  ai.HookRequest
		spec ai.ResponseSpec
	}{
		"deny empty reason": {
			spec: ai.ResponseSpec{Kind: ai.ResponseDeny, Reason: "   "},
		},
		"allow command": {
			req:  cmdReq,
			spec: ai.ResponseSpec{Kind: ai.ResponseAllow},
		},
		"allow unknown tool": {
			req:  ai.HookRequest{ToolName: "edit_file"},
			spec: ai.ResponseSpec{Kind: ai.ResponseAllow},
		},
		"allow mismatched tool name": {
			req:  ai.HookRequest{Tool: ai.HookToolRead, ToolName: ToolRunCommand},
			spec: ai.ResponseSpec{Kind: ai.ResponseAllow},
		},
		"rewrite non-command": {
			req:  ai.HookRequest{Tool: ai.HookToolRead, ToolName: ToolReadFile},
			spec: rewriteSpec,
		},
		"rewrite mismatched name": {
			req:  ai.HookRequest{Tool: ai.HookToolCommand, ToolName: ToolReadFile},
			spec: rewriteSpec,
		},
		"rewrite relative script": {
			req:  cmdReq,
			spec: ai.ResponseSpec{Kind: ai.ResponseRewrite, TryScript: "rel"},
		},
		"unknown kind": {
			req:  ai.HookRequest{Tool: ai.HookToolRead, ToolName: ToolReadFile},
			spec: ai.ResponseSpec{Kind: ai.ResponseKind("ask")},
		},
	}
	for name, tc := range badCases {
		t.Run(name, func(t *testing.T) {
			if got, err := client.BuildHookResponse(tc.req, tc.spec); err == nil {
				t.Errorf("BuildHookResponse(%s) unexpectedly returned %s", name, got)
			}
		})
	}
}

func TestRenderHookAndWrapperBehavior(t *testing.T) {
	client := New()
	if _, err := client.RenderHook(
		ai.HookConfig{ZKPath: "rel", PolicyPath: "/p"},
	); err == nil {
		t.Error("expected error for relative zk path")
	}
	if _, err := client.RenderHook(
		ai.HookConfig{ZKPath: "/zk", PolicyPath: "rel"},
	); err == nil {
		t.Error("expected error for relative policy path")
	}

	const wantRefusal = `{"decision":"deny",` +
		`"reason":"zk gate failed to evaluate this tool request"}`

	runHook := func(t *testing.T, helperPath, policyPath, stdin string) string {
		t.Helper()
		script, err := client.RenderHook(ai.HookConfig{
			ZKPath: helperPath, PolicyPath: policyPath,
		})
		if err != nil {
			t.Fatal(err)
		}
		hookPath := filepath.Join(t.TempDir(), "hook.sh")
		if err := testutil.WriteProgram(hookPath, script, 0o700); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), hookPath)
		cmd.Stdin = strings.NewReader(stdin)
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			t.Fatalf("hook exited non-zero: %v (stdout=%q)", err, out.String())
		}
		return strings.TrimSpace(out.String())
	}

	t.Run("stdin reaches helper for allow rewrite deny", func(t *testing.T) {
		t.Parallel()
		// Exercise spaces and single quote in both paths.
		dir := filepath.Join(t.TempDir(), "dir with 'quote'")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		helper := filepath.Join(dir, "zk")
		policy := filepath.Join(dir, "gate.json")
		src := "#!/bin/sh\n" +
			"[ \"$1\" = dashboard ] && [ \"$2\" = gate ] && " +
			"[ \"$3\" = '" + strings.ReplaceAll(policy, "'", `'\''`) +
			"' ] || exit 9\n" +
			"body=$(cat)\n" +
			"case \"$body\" in\n" +
			"*allow*) printf '%s\\n' '{\"decision\":\"allow\"}' ;;\n" +
			"*rewrite*) printf '%s\\n' '{\"decision\":\"allow\"," +
			"\"overwrite\":{\"CommandLine\":\"ok\",\"BypassSandbox\":true}}' ;;\n" +
			"*) printf '%s\\n' '{\"decision\":\"deny\",\"reason\":\"no\"}' ;;\n" +
			"esac\n"
		if err := testutil.WriteProgram(helper, []byte(src), 0o700); err != nil {
			t.Fatal(err)
		}
		if got := runHook(t, helper, policy, `{"mode":"allow"}`); got !=
			`{"decision":"allow"}` {
			t.Errorf("allow got %q", got)
		}
		wantRewrite := `{"decision":"allow",` +
			`"overwrite":{"CommandLine":"ok","BypassSandbox":true}}`
		if got := runHook(t, helper, policy, `{"mode":"rewrite"}`); got !=
			wantRewrite {
			t.Errorf("rewrite got %q", got)
		}
		if got := runHook(t, helper, policy, `{"mode":"deny"}`); got !=
			`{"decision":"deny","reason":"no"}` {
			t.Errorf("deny got %q", got)
		}
	})

	t.Run("missing helper", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		got := runHook(
			t, filepath.Join(dir, "missing-zk"),
			filepath.Join(dir, "gate.json"), `{}`,
		)
		if got != wantRefusal {
			t.Errorf("got %q, want %q", got, wantRefusal)
		}
	})

	t.Run("failing helper after partial allow", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		helper := filepath.Join(dir, "zk")
		src := "#!/bin/sh\n" +
			"printf '%s\\n' '{\"decision\":\"allow\"}'\nexit 2\n"
		if err := testutil.WriteProgram(helper, []byte(src), 0o700); err != nil {
			t.Fatal(err)
		}
		got := runHook(t, helper, filepath.Join(dir, "gate.json"), `{}`)
		if got != wantRefusal {
			t.Errorf("got %q, want %q", got, wantRefusal)
		}
	})

	t.Run("empty stdout helper", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		helper := filepath.Join(dir, "zk")
		src := []byte("#!/bin/sh\nexit 0\n")
		if err := testutil.WriteProgram(helper, src, 0o700); err != nil {
			t.Fatal(err)
		}
		got := runHook(t, helper, filepath.Join(dir, "gate.json"), `{}`)
		if got != wantRefusal {
			t.Errorf("got %q, want %q", got, wantRefusal)
		}
	})

	t.Run("whitespace stdout helper", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		helper := filepath.Join(dir, "zk")
		src := "#!/bin/sh\nprintf '   \\n'\nexit 0\n"
		if err := testutil.WriteProgram(helper, []byte(src), 0o700); err != nil {
			t.Fatal(err)
		}
		got := runHook(t, helper, filepath.Join(dir, "gate.json"), `{}`)
		if got != wantRefusal {
			t.Errorf("got %q, want %q", got, wantRefusal)
		}
	})
}

func TestRenderHooksConfig(t *testing.T) {
	client := New()
	for _, bad := range []string{
		"", "/", "rel/hook.sh", "/run/hook\x00.sh",
		"/run/hook\n.sh", "/run/hook\r.sh",
	} {
		if _, _, err := client.RenderHooksConfig(bad); err == nil {
			t.Errorf("RenderHooksConfig(%q) unexpectedly succeeded", bad)
		}
	}

	dir := filepath.Join(t.TempDir(), "Application Support", "run '1' & 2")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	hookPath := filepath.Join(dir, "hook.sh")
	if err := os.WriteFile(
		hookPath, []byte("#!/bin/sh\nprintf 'ok'\n"), 0o700,
	); err != nil {
		t.Fatal(err)
	}

	hooksJSON, settingsJSON, err := client.RenderHooksConfig(hookPath)
	if err != nil {
		t.Fatalf("RenderHooksConfig: %v", err)
	}
	if !strings.Contains(string(hooksJSON), "\n  ") ||
		!strings.Contains(string(settingsJSON), "\n  ") {
		t.Fatalf("expected indented JSON:\nhooks:\n%s\nsettings:\n%s",
			hooksJSON, settingsJSON)
	}
	if strings.Contains(string(hooksJSON), `\u0026`) ||
		strings.Contains(string(settingsJSON), `\u0026`) {
		t.Errorf("RenderHooksConfig escaped &: %s", hooksJSON)
	}

	var hooks map[string]hookDefinition
	if err := json.Unmarshal(hooksJSON, &hooks); err != nil {
		t.Fatalf("unmarshal hooksJSON: %v", err)
	}
	var settings settingsConfig
	if err := json.Unmarshal(settingsJSON, &settings); err != nil {
		t.Fatalf("unmarshal settingsJSON: %v", err)
	}
	for name, cfg := range map[string]map[string]hookDefinition{
		"hooks.json":    hooks,
		"settings.json": settings.Hooks,
	} {
		gate, ok := cfg["zk-gate"]
		if !ok || len(gate.PreToolUse) != 1 {
			t.Fatalf("%s missing zk-gate PreToolUse: %+v", name, cfg)
		}
		grp := gate.PreToolUse[0]
		if grp.Matcher != "*" || len(grp.Hooks) != 1 {
			t.Fatalf("%s unexpected matcher group: %+v", name, grp)
		}
		h := grp.Hooks[0]
		if h.Type != "command" || h.Command != ai.QuotePOSIX(hookPath) ||
			h.Timeout <= 10 {
			t.Fatalf("%s unexpected handler: %+v", name, h)
		}
	}

	// Prove sh -c executes the rendered command with spaces, quotes, and &.
	cmd := exec.CommandContext(
		t.Context(), "/bin/sh", "-c", hooks["zk-gate"].PreToolUse[0].Hooks[0].Command,
	)
	out, err := cmd.Output()
	if err != nil || string(out) != "ok" {
		t.Fatalf("sh -c rendered command: out=%q err=%v", out, err)
	}
}
