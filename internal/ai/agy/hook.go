// Package agy talks to Antigravity's CLI (agy), which runs an AI reviewer on
// a pull request.
//
// Before agy lets the reviewer read a file, run a shell command, check a
// background task, or write a file, agy runs a small shell script (the hook)
// and sends the requested action to it as JSON. That script calls zk's gate,
// which decides whether the action is allowed, refused, or must be routed
// through the run's confined command runner.
//
// This file builds the JSON reply agy expects, wraps every allowed shell
// command so it runs through the confined runner instead of directly on the
// machine, renders the shell script that refuses the action if zk is missing,
// crashes, or prints nothing, and renders the hook config files agy loads.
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

func rewriteCommand(tryPath, commandLine string) (string, error) {
	if !ai.ValidAbsPath(tryPath) || strings.TrimSpace(commandLine) == "" ||
		strings.ContainsRune(commandLine, 0) {
		return "", errors.New("invalid runner path or command line")
	}
	return ai.QuotePOSIX(tryPath) + " -- " + ai.QuotePOSIX(commandLine), nil
}

// BuildHookResponse encodes a PreToolUse hook JSON response for req and spec.
// Rewritten commands emit BypassSandbox: true alongside CommandLine so agy
// executes the confined runner without double-sandboxing it.
func (Client) BuildHookResponse(
	req ai.HookRequest, spec ai.ResponseSpec,
) ([]byte, error) {
	resp, err := buildHookResponse(req, spec)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err = enc.Encode(resp)
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), err
}

func buildHookResponse(
	req ai.HookRequest, spec ai.ResponseSpec,
) (hookResponse, error) {
	switch spec.Kind {
	case ai.ResponseDeny:
		if strings.TrimSpace(spec.Reason) == "" {
			return hookResponse{}, errors.New("deny response requires a reason")
		}
		return hookResponse{Decision: decisionDeny, Reason: spec.Reason}, nil
	case ai.ResponseAllow:
		if !canAllowTool(req) {
			return hookResponse{}, fmt.Errorf("%q cannot be allowed", req.ToolName)
		}
		return hookResponse{Decision: decisionAllow}, nil
	case ai.ResponseRewrite:
		if req.Tool != ai.HookToolCommand || req.ToolName != ToolRunCommand {
			return hookResponse{}, fmt.Errorf("%q cannot be rewritten", req.ToolName)
		}
		rewritten, err := rewriteCommand(spec.TryScript, req.CommandLine)
		if err != nil {
			return hookResponse{}, err
		}
		return hookResponse{
			Decision:  decisionAllow,
			Overwrite: &commandOverwrite{rewritten, true},
		}, nil
	default:
		return hookResponse{}, fmt.Errorf("unknown response kind %q", spec.Kind)
	}
}

func canAllowTool(req ai.HookRequest) bool {
	switch req.Tool {
	case ai.HookToolRead:
		return req.ToolName == ToolReadFile
	case ai.HookToolTask:
		return req.ToolName == ToolManageTask
	case ai.HookToolWrite:
		return req.ToolName == ToolWriteFile
	default:
		return false
	}
}
