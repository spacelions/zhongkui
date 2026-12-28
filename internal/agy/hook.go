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
)

//go:embed hook.sh.tmpl
var hookScriptTemplate string

var parsedHookTemplate = template.Must(
	template.New("hook.sh").Parse(hookScriptTemplate),
)

// Tool names and limits in agy's PreToolUse wire protocol.
const (
	ToolReadFile        = "read_file"
	ToolRunCommand      = "run_command"
	ToolManageTask      = "manage_task"
	ToolWriteFile       = "write_file"
	MaxHookBytes        = 1 << 20
	hookEventPreToolUse = "PreToolUse"
	decisionAllow       = "allow"
	decisionDeny        = "deny"
)

// ResponseKind is the outcome of a PreToolUse hook reply.
type ResponseKind string

// Response kinds emitted in PreToolUse hook replies.
const (
	ResponseAllow   ResponseKind = "allow"
	ResponseRewrite ResponseKind = "rewrite"
	ResponseDeny    ResponseKind = "deny"
)

// HookRequest holds the decoded agy PreToolUse hook fields used by zk's gate.
type HookRequest struct {
	ConversationID, ArtifactDirectoryPath string
	ToolName, Path, Content               string
	CommandLine, TaskAction, TaskID       string
	Append, HasArtifactMetadata           bool
	BypassSandbox, IsDaemon               bool
}

// ResponseSpec describes the hook response to emit for a decoded request.
type ResponseSpec struct {
	Kind              ResponseKind
	Reason, TryScript string
}

// HookConfig supplies the pinned absolute paths embedded into hook.sh.
type HookConfig struct {
	ZKPath, PolicyPath string
}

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
func RenderHooksConfig(
	hookPath string,
) (hooksJSON, settingsJSON []byte, err error) {
	if !validAbsPath(hookPath) {
		return nil, nil, errors.New("hook path must be a valid absolute path")
	}
	hooks := map[string]hookDefinition{
		"zk-gate": {
			PreToolUse: []hookMatcherGroup{{
				Matcher: "*",
				Hooks: []hookCommand{{
					Type:    "command",
					Command: quotePOSIX(hookPath),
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
func RenderHook(cfg HookConfig) ([]byte, error) {
	if !validAbsPath(cfg.ZKPath) || !validAbsPath(cfg.PolicyPath) {
		return nil, errors.New("zk and policy paths must be valid absolute paths")
	}
	var out bytes.Buffer
	err := parsedHookTemplate.Execute(&out, struct{ ZKPath, PolicyPath string }{
		quotePOSIX(cfg.ZKPath), quotePOSIX(cfg.PolicyPath),
	})
	return out.Bytes(), err
}

func quotePOSIX(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func rewriteCommand(tryPath, commandLine string) (string, error) {
	if !validAbsPath(tryPath) || strings.TrimSpace(commandLine) == "" ||
		strings.ContainsRune(commandLine, 0) {
		return "", errors.New("invalid runner path or command line")
	}
	return quotePOSIX(tryPath) + " -- " + quotePOSIX(commandLine), nil
}

// BuildResponse encodes a PreToolUse hook JSON response for req and spec.
// Rewritten commands emit BypassSandbox: true alongside CommandLine so agy
// executes the confined runner without double-sandboxing it.
func BuildResponse(req HookRequest, spec ResponseSpec) ([]byte, error) {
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
	req HookRequest, spec ResponseSpec,
) (hookResponse, error) {
	switch spec.Kind {
	case ResponseDeny:
		if strings.TrimSpace(spec.Reason) == "" {
			return hookResponse{}, errors.New("deny response requires a reason")
		}
		return hookResponse{Decision: decisionDeny, Reason: spec.Reason}, nil
	case ResponseAllow:
		if req.ToolName != ToolReadFile &&
			req.ToolName != ToolManageTask &&
			req.ToolName != ToolWriteFile {
			return hookResponse{}, fmt.Errorf("%q cannot be allowed", req.ToolName)
		}
		return hookResponse{Decision: decisionAllow}, nil
	case ResponseRewrite:
		if req.ToolName != ToolRunCommand {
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

func validAbsPath(path string) bool {
	return len(path) >= 2 && path[0] == '/' &&
		!strings.ContainsAny(path, "\x00\r\n")
}
