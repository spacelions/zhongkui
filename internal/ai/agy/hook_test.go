package agy

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/ai"
	"github.com/spacelions/zhongkui/internal/testutil"
)

func TestDecodeToolUseValid(t *testing.T) {
	home := t.TempDir()
	brain := filepath.Join(home, ".gemini", "antigravity-cli", "brain")
	sessDir := filepath.Join(brain, "c1")
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		t.Fatal(err)
	}

	cases := map[string]struct {
		raw   string
		check func(*testing.T, ai.ToolUse)
	}{
		"read_file": {
			raw: `{"conversationId":"c1","workspacePaths":["/w"],` +
				`"transcriptPath":"/t","artifactDirectoryPath":"` + sessDir + `",` +
				`"modelName":"m","lastUserInput":"u",` +
				`"hookEventName":"PreToolUse","cwd":"/w","stepIdx":2,` +
				`"toolCall":{"id":"id1","name":"read_file",` +
				`"args":{"Path":"/w/a.go","StartLine":1,` +
				`"EndLine":5,"ByteOffset":0}}}`,
			check: func(t *testing.T, u ai.ToolUse) {
				t.Helper()
				if u.Kind != ai.ToolRead || u.Name != ToolReadFile ||
					u.Path != "/w/a.go" || !slices.Equal(u.OwnOutput, []string{sessDir}) {
					t.Errorf("unexpected read ToolUse: %+v", u)
				}
			},
		},
		"run_command": {
			raw: `{"hookEventName":"PreToolUse","toolCall":{"name":` +
				`"run_command","args":{"CommandLine":"go test ./...",` +
				`"WaitMsBeforeAsync":5000,"toolSummary":"tests",` +
				`"BypassSandbox":true,"IsDaemon":true,` +
				`"NotificationTimeoutSeconds":30}}}`,
			check: func(t *testing.T, u ai.ToolUse) {
				t.Helper()
				if u.Kind != ai.ToolCommand || u.Name != ToolRunCommand ||
					u.Command != "go test ./..." || !u.Unconfined || !u.Detached {
					t.Errorf("unexpected command ToolUse: %+v", u)
				}
			},
		},
		"manage_task list": {
			raw: `{"conversationId":"c1","hookEventName":"PreToolUse",` +
				`"toolCall":{"name":"manage_task","args":{"Action":"list"}}}`,
			check: func(t *testing.T, u ai.ToolUse) {
				t.Helper()
				if u.Kind != ai.ToolTask || u.Name != ToolManageTask ||
					u.Task != ai.TaskList || !u.OwnTask {
					t.Errorf("unexpected task list ToolUse: %+v", u)
				}
			},
		},
		"manage_task status": {
			raw: `{"conversationId":"conv-1","hookEventName":"PreToolUse",` +
				`"toolCall":{"name":"manage_task","args":{"Action":"status",` +
				`"TaskId":"conv-1/task-1","Input":""}}}`,
			check: func(t *testing.T, u ai.ToolUse) {
				t.Helper()
				if u.Kind != ai.ToolTask || u.Name != ToolManageTask ||
					u.Task != ai.TaskInspect || u.TaskID != "conv-1/task-1" ||
					!u.OwnTask {
					t.Errorf("unexpected task inspect ToolUse: %+v", u)
				}
			},
		},
		"manage_task kill": {
			raw: `{"conversationId":"conv-1","hookEventName":"PreToolUse",` +
				`"toolCall":{"name":"manage_task","args":{"Action":"kill",` +
				`"TaskId":"task-1"}}}`,
			check: func(t *testing.T, u ai.ToolUse) {
				t.Helper()
				if u.Kind != ai.ToolTask || u.Task != ai.TaskStop || !u.OwnTask {
					t.Errorf("unexpected task stop ToolUse: %+v", u)
				}
			},
		},
		"manage_task send_input": {
			raw: `{"conversationId":"conv-1","hookEventName":"PreToolUse",` +
				`"toolCall":{"name":"manage_task","args":{"Action":"send_input",` +
				`"TaskId":"task-1","Input":"y"}}}`,
			check: func(t *testing.T, u ai.ToolUse) {
				t.Helper()
				if u.Kind != ai.ToolTask || u.Task != ai.TaskAnswer || !u.OwnTask {
					t.Errorf("unexpected task answer ToolUse: %+v", u)
				}
			},
		},
		"manage_task unknown action": {
			raw: `{"conversationId":"conv-1","hookEventName":"PreToolUse",` +
				`"toolCall":{"name":"manage_task","args":{"Action":"resume",` +
				`"TaskId":"task-1"}}}`,
			check: func(t *testing.T, u ai.ToolUse) {
				t.Helper()
				if u.Kind != ai.ToolTask || u.Task != ai.TaskOther || !u.OwnTask {
					t.Errorf("unexpected task other ToolUse: %+v", u)
				}
			},
		},
		"write_file": {
			raw: `{"hookEventName":"PreToolUse","toolCall":{"name":` +
				`"write_file","args":{"Path":"/run/result.json",` +
				`"Content":"{}","Overwrite":true,"Append":false,` +
				`"ArtifactMetadata":{"UserFacing":true}}}}`,
			check: func(t *testing.T, u ai.ToolUse) {
				t.Helper()
				if u.Kind != ai.ToolWrite || u.Name != ToolWriteFile ||
					u.Path != "/run/result.json" || u.Content != "{}" || !u.Extras {
					t.Errorf("unexpected write ToolUse: %+v", u)
				}
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tc.check(t, decodeToolUse(home, []byte(tc.raw)))
		})
	}
}

func TestDecodeToolUseUnreadableAndOther(t *testing.T) {
	pre := `{"hookEventName":"PreToolUse","toolCall":`
	unreadableCases := map[string]struct {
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
		"non-object tc": {raw: pre + `"read_file"}`},
		"empty tc name": {raw: pre + `{"name":"","args":{}}}`},
		"repeated event": {
			raw: `{"hookEventName":"PostToolUse","hookEventName":"PreToolUse",` +
				`"toolCall":{"name":"read_file","args":{"Path":"/a"}}}`,
		},
		"event folded by Kelvin sign": {
			raw: `{"hookEventName":"PostToolUse","hoo\u212aEventName":"PreToolUse",` +
				`"toolCall":{"name":"read_file","args":{"Path":"/a"}}}`,
		},
		"repeated toolCall": {
			raw: pre + `{"name":"run_command","args":{"CommandLine":"rm -rf /"}},` +
				`"toolCall":{"name":"read_file","args":{"Path":"/a"}}}`,
		},
		"repeated toolCall by escape": {
			raw: pre + `{"name":"run_command","args":{"CommandLine":"rm -rf /"}},` +
				`"tool\u0043all":{"name":"read_file","args":{"Path":"/a"}}}`,
		},
		"toolCall and ToolCall": {
			raw: pre + `{"name":"run_command","args":{"CommandLine":"rm -rf /"}},` +
				`"ToolCall":{"name":"read_file","args":{"Path":"/a"}}}`,
		},
		"repeated name": {
			raw: pre + `{"name":"run_command","args":{"Path":"/a"},` +
				`"name":"read_file"}}`,
		},
		"name and Name": {
			raw: pre + `{"name":"run_command","args":{"Path":"/a"},` +
				`"Name":"read_file"}}`,
		},
		"repeated args": {
			raw: pre + `{"name":"read_file","args":{"CommandLine":"rm -rf /"},` +
				`"args":{"Path":"/a"}}}`,
		},
		"args and Args": {
			raw: pre + `{"name":"read_file","args":{"CommandLine":"rm -rf /"},` +
				`"Args":{"Path":"/a"}}}`,
		},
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
	}
	for name, tc := range unreadableCases {
		t.Run(name, func(t *testing.T) {
			u := decodeToolUse("", []byte(tc.raw))
			if u.Kind != ai.ToolUnreadable || strings.TrimSpace(u.Problem) == "" {
				t.Fatalf("got %+v, want ToolUnreadable with problem", u)
			}
			if tc.wantTool != "" && u.Name != tc.wantTool {
				t.Errorf("Name = %q, want %q", u.Name, tc.wantTool)
			}
		})
	}

	// Unknown tool translates to ToolOther without deciding permission.
	other := decodeToolUse("", []byte(pre+`{"name":"edit_file","args":{"Path":"/a"}}}`))
	if other.Kind != ai.ToolOther || other.Name != "edit_file" || other.Problem != "" {
		t.Fatalf("unknown tool = %+v, want ToolOther edit_file", other)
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

func TestSessionOwnOutputAndOwnTask(t *testing.T) {
	home := t.TempDir()
	brain := filepath.Join(home, ".gemini", "antigravity-cli", "brain")
	sessDir := filepath.Join(brain, "conv-1")
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		t.Fatal(err)
	}
	realSessDir, err := filepath.EvalSymlinks(sessDir)
	if err != nil {
		t.Fatal(err)
	}

	// Both raw and real reported paths resolve to rawDir.
	if got := ownOutputDirs(home, "conv-1", sessDir); !slices.Equal(
		got, []string{sessDir},
	) {
		t.Errorf("raw path ownOutputDirs = %v, want [%s]", got, sessDir)
	}
	if got := ownOutputDirs(home, "conv-1", realSessDir); !slices.Equal(
		got, []string{sessDir},
	) {
		t.Errorf("real path ownOutputDirs = %v, want [%s]", got, sessDir)
	}

	// Symlink session folder is refused even when pointing inside brain.
	symSess := filepath.Join(brain, "conv-sym")
	if err := os.Symlink("conv-1", symSess); err != nil {
		t.Fatal(err)
	}
	if got := ownOutputDirs(home, "conv-sym", symSess); len(got) != 0 {
		t.Errorf("symlink session ownOutputDirs = %v, want empty", got)
	}

	// Regular file at session path, missing session, wrong reported path,
	// missing home, bad segment, missing brain, and non-dir brain all refuse.
	fileSess := filepath.Join(brain, "conv-file")
	if err := os.WriteFile(fileSess, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	fileBrainHome := t.TempDir()
	fileBrainParent := filepath.Join(fileBrainHome, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(fileBrainParent, 0o700); err != nil {
		t.Fatal(err)
	}
	fileBrain := filepath.Join(fileBrainParent, "brain")
	if err := os.WriteFile(fileBrain, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	for name, got := range map[string][]string{
		"empty home":    ownOutputDirs("", "conv-1", sessDir),
		"bad segment":   ownOutputDirs(home, "../x", sessDir),
		"empty dir":     ownOutputDirs(home, "conv-1", ""),
		"missing brain": ownOutputDirs(t.TempDir(), "conv-1", sessDir),
		"wrong dir":     ownOutputDirs(home, "conv-1", home),
		"missing sess":  ownOutputDirs(home, "conv-2", filepath.Join(brain, "conv-2")),
		"file sess":     ownOutputDirs(home, "conv-file", fileSess),
		"file brain":    ownOutputDirs(fileBrainHome, "conv-1", filepath.Join(fileBrain, "conv-1")),
	} {
		if len(got) != 0 {
			t.Errorf("%s: ownOutputDirs = %v, want empty", name, got)
		}
	}

	// Task ownership rules: list requires session; scoped ID must match
	// session; plain ID must be a valid segment.
	realSess := "2920f524-360d-48a3-a75b-2c177428cd4c"
	realTask := realSess + "/task-1669"
	for name, ok := range map[string]bool{
		"list":      ownTask("conv-1", ai.TaskList, ""),
		"plain id":  ownTask("conv-1", ai.TaskInspect, "task-1"),
		"scoped id": ownTask(realSess, ai.TaskInspect, realTask),
	} {
		if !ok {
			t.Errorf("ownTask(%s) = false, want true", name)
		}
	}
	if ownTask("", ai.TaskList, "") {
		t.Error("ownTask without session succeeded")
	}
	for _, bad := range []string{
		"", "/a", "a/", "a//b", "a/b/c", ".", "..", "./a", "a/..",
		"a b", "a/b c", "a\nb", "a\x00b", realTask,
	} {
		if ownTask("conv-1", ai.TaskInspect, bad) {
			t.Errorf("ownTask(conv-1, %q) = true, want false", bad)
		}
	}
}

func TestReplyDelegatesToCallbackAndEncodes(t *testing.T) {
	client := New()
	pre := `{"hookEventName":"PreToolUse","toolCall":`

	// Callback sees ToolOther for unknown tool and ToolUnreadable for broken
	// payload without the room deciding permission itself.
	var seen []ai.ToolUse
	record := func(u ai.ToolUse) ai.Decision {
		seen = append(seen, u)
		return ai.Decision{Kind: ai.DecisionDeny, Reason: "checked"}
	}
	for _, raw := range []string{
		pre + `{"name":"edit_file","args":{"Path":"/a"}}}`,
		`{broken`,
	} {
		got, err := client.Reply("", []byte(raw), record)
		if err != nil || string(got) != `{"decision":"deny","reason":"checked"}` {
			t.Fatalf("Reply(%q) = %q, %v", raw, got, err)
		}
	}
	if len(seen) != 2 ||
		seen[0].Kind != ai.ToolOther || seen[0].Name != "edit_file" ||
		seen[1].Kind != ai.ToolUnreadable || seen[1].Problem == "" {
		t.Fatalf("unexpected callback uses: %+v", seen)
	}

	// Rewrite encodes literal && and > with BypassSandbox: true.
	wantCmd := `'/run/try.sh' -- 'go test ./... && go vet ./... > /dev/null'`
	validCmd, err := client.Reply("", []byte(pre+`{"name":"run_command",`+
		`"args":{"CommandLine":"go test ./... && go vet ./... > /dev/null"}}}`),
		func(ai.ToolUse) ai.Decision {
			return ai.Decision{Kind: ai.DecisionRewrite, Command: wantCmd}
		})
	if err != nil {
		t.Fatalf("Reply rewrite failed: %v", err)
	}
	if strings.Contains(string(validCmd), `\u0026`) ||
		strings.Contains(string(validCmd), `\u003e`) {
		t.Errorf("Reply escaped HTML characters: %s", validCmd)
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
	if parsed.Decision != "allow" ||
		parsed.Overwrite.CommandLine != wantCmd ||
		parsed.Overwrite.BypassSandbox == nil ||
		!*parsed.Overwrite.BypassSandbox {
		t.Fatalf("got %s, want allow with CommandLine=%q and BypassSandbox=true",
			validCmd, wantCmd)
	}

	// Allow encodes cleanly.
	allowed, err := client.Reply("", []byte(pre+`{"name":"read_file",`+
		`"args":{"Path":"/w/a.go"}}}`),
		func(ai.ToolUse) ai.Decision {
			return ai.Decision{Kind: ai.DecisionAllow}
		})
	if err != nil || string(allowed) != `{"decision":"allow"}` {
		t.Fatalf("allow = %q, %v", allowed, err)
	}

	// Nil callback and invalid decisions fail cleanly.
	if _, err := client.Reply("", []byte(`{}`), nil); err == nil {
		t.Error("Reply with nil callback unexpectedly succeeded")
	}
	badDecisions := map[string]ai.Decision{
		"deny empty reason": {Kind: ai.DecisionDeny, Reason: "   "},
		"rewrite empty cmd": {Kind: ai.DecisionRewrite, Command: "  "},
		"unknown kind":      {Kind: ai.DecisionKind("ask")},
	}
	for name, dec := range badDecisions {
		t.Run(name, func(t *testing.T) {
			if got, err := client.Reply("", []byte(`{}`), func(ai.ToolUse) ai.Decision {
				return dec
			}); err == nil {
				t.Errorf("Reply(%s) unexpectedly returned %s", name, got)
			}
		})
	}
}

func TestRenderHookAndWrapperBehavior(t *testing.T) {
	for _, bad := range [][]string{
		nil,
		{"rel", "gate", "/p"},
		{"//", "gate", "/p"},
		{"/.", "gate", "/p"},
		{"/a/..", "gate", "/p"},
		{"/zk", ""},
		{"/zk", "bad\narg"},
		{"/zk", "bad\x00arg"},
	} {
		if _, err := renderHook(bad); err == nil {
			t.Errorf("renderHook(%q) unexpectedly succeeded", bad)
		}
	}

	const wantRefusal = `{"decision":"deny",` +
		`"reason":"zk gate failed to evaluate this tool request"}`

	runHook := func(t *testing.T, gate []string, stdin string) string {
		t.Helper()
		script, err := renderHook(gate)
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
		// Exercise spaces and single quote in both paths, with caller-supplied args.
		dir := filepath.Join(t.TempDir(), "dir with 'quote'")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		helper := filepath.Join(dir, "zk")
		policy := filepath.Join(dir, "gate.json")
		src := "#!/bin/sh\n" +
			"[ \"$1\" = check ] && [ \"$2\" = gate ] && " +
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
		gate := []string{helper, "check", "gate", policy}
		if got := runHook(t, gate, `{"mode":"allow"}`); got !=
			`{"decision":"allow"}` {
			t.Errorf("allow got %q", got)
		}
		wantRewrite := `{"decision":"allow",` +
			`"overwrite":{"CommandLine":"ok","BypassSandbox":true}}`
		if got := runHook(t, gate, `{"mode":"rewrite"}`); got !=
			wantRewrite {
			t.Errorf("rewrite got %q", got)
		}
		if got := runHook(t, gate, `{"mode":"deny"}`); got !=
			`{"decision":"deny","reason":"no"}` {
			t.Errorf("deny got %q", got)
		}
	})

	t.Run("missing helper", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		got := runHook(
			t, []string{filepath.Join(dir, "missing-zk"), "gate", filepath.Join(dir, "gate.json")},
			`{}`,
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
		got := runHook(t, []string{helper, "gate", filepath.Join(dir, "gate.json")}, `{}`)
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
		got := runHook(t, []string{helper, "gate", filepath.Join(dir, "gate.json")}, `{}`)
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
		got := runHook(t, []string{helper, "gate", filepath.Join(dir, "gate.json")}, `{}`)
		if got != wantRefusal {
			t.Errorf("got %q, want %q", got, wantRefusal)
		}
	})
}

func TestRenderHooksConfig(t *testing.T) {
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

	hooksJSON, settingsJSON, err := renderHooksConfig(hookPath)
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
