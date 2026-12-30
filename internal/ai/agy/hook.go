// Package agy talks to Antigravity's CLI (agy), which runs an AI reviewer on
// a pull request.
//
// Before agy lets the reviewer read a file, run a shell command, check a
// background task, or write a file, agy runs a small shell script (the hook)
// and sends the requested action to it as JSON. That script calls zk's gate,
// which decides whether the action is allowed, refused, or must be routed
// through the run's confined command runner.
//
// This file translates agy hook requests and zk decisions without deciding
// permission itself, renders the shell script that refuses the action if zk is
// missing, crashes, or prints nothing, and renders the hook config files agy
// loads.
package agy

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"text/template"

	"github.com/spacelions/zhongkui/internal/ai"
)

//go:embed hook.sh.tmpl
var hookScriptTemplate string

var parsedHookTemplate = template.Must(
	template.New("hook.sh").Parse(hookScriptTemplate),
)

// Tool names and constants in agy's PreToolUse wire protocol.
const (
	ToolReadFile        = "read_file"
	ToolRunCommand      = "run_command"
	ToolManageTask      = "manage_task"
	ToolWriteFile       = "write_file"
	hookEventPreToolUse = "PreToolUse"
	decisionAllow       = "allow"
	decisionDeny        = "deny"
)

type commandOverwrite struct {
	CommandLine   string
	BypassSandbox bool
}

type hookResponse struct {
	Decision  string            `json:"decision"`
	Reason    string            `json:"reason,omitempty"`
	Overwrite *commandOverwrite `json:"overwrite,omitempty"`
}

type hookCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

type hookMatcherGroup struct {
	Matcher string        `json:"matcher"`
	Hooks   []hookCommand `json:"hooks"`
}

type hookDefinition struct {
	PreToolUse []hookMatcherGroup `json:"PreToolUse"`
}

type settingsConfig struct {
	Hooks map[string]hookDefinition `json:"hooks"`
}

// RenderHooksConfig builds the indented hooks.json and settings.json files
// that wire agy's PreToolUse hook to hookPath.
func (Client) RenderHooksConfig(
	hookPath string,
) (hooksJSON, settingsJSON []byte, err error) {
	if !ai.ValidAbsPath(hookPath) {
		return nil, nil, errors.New("hook path must be a valid absolute path")
	}
	hooks := map[string]hookDefinition{
		"zk-gate": {
			PreToolUse: []hookMatcherGroup{{
				Matcher: "*",
				Hooks: []hookCommand{{
					Type:    "command",
					Command: ai.QuotePOSIX(hookPath),
					Timeout: 15,
				}},
			}},
		},
	}
	hooksJSON, err1 := encodeIndentedJSON(hooks)
	settingsJSON, err2 := encodeIndentedJSON(settingsConfig{Hooks: hooks})
	return hooksJSON, settingsJSON, errors.Join(err1, err2)
}

func encodeIndentedJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(v)
	return buf.Bytes(), err
}

// RenderHook renders hook.sh.tmpl with POSIX-quoted pinned paths.
func (Client) RenderHook(cfg ai.HookConfig) ([]byte, error) {
	if !ai.ValidAbsPath(cfg.ZKPath) || !ai.ValidAbsPath(cfg.PolicyPath) {
		return nil, errors.New("zk and policy paths must be valid absolute paths")
	}
	var out bytes.Buffer
	err := parsedHookTemplate.Execute(&out, struct{ ZKPath, PolicyPath string }{
		ai.QuotePOSIX(cfg.ZKPath), ai.QuotePOSIX(cfg.PolicyPath),
	})
	return out.Bytes(), err
}

// Reply decodes one agy PreToolUse request into zk's ToolUse, passes it to
// decide, and encodes the resulting Decision in agy's wire format without
// deciding permission itself. Rewritten commands emit BypassSandbox: true
// alongside CommandLine so agy executes the confined command without
// double-sandboxing it.
func (Client) Reply(
	home string, raw []byte, decide func(ai.ToolUse) ai.Decision,
) ([]byte, error) {
	if decide == nil {
		return nil, errors.New("decision callback is required")
	}
	resp, err := encodeDecision(decide(decodeToolUse(home, raw)))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err = enc.Encode(resp)
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), err
}

func encodeDecision(dec ai.Decision) (hookResponse, error) {
	switch dec.Kind {
	case ai.DecisionDeny:
		if strings.TrimSpace(dec.Reason) == "" {
			return hookResponse{}, errors.New("deny decision requires a reason")
		}
		return hookResponse{Decision: decisionDeny, Reason: dec.Reason}, nil
	case ai.DecisionAllow:
		return hookResponse{Decision: decisionAllow}, nil
	case ai.DecisionRewrite:
		if strings.TrimSpace(dec.Command) == "" ||
			strings.ContainsRune(dec.Command, 0) {
			return hookResponse{}, errors.New("rewrite decision requires a command")
		}
		return hookResponse{
			Decision:  decisionAllow,
			Overwrite: &commandOverwrite{dec.Command, true},
		}, nil
	default:
		return hookResponse{}, fmt.Errorf("unknown decision kind %q", dec.Kind)
	}
}
