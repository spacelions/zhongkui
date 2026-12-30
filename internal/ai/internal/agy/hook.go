// Package agy is Antigravity's CLI (agy) room behind internal/ai.
//
// Before agy lets the reviewer read a file, run a shell command, check a
// background task, or write a file, agy runs a small shell script (the hook)
// and sends the requested action to it as JSON. That script calls the gate
// command handed in by the runner, which decides whether the action is
// allowed, refused, or must be routed through the run's confined command
// runner.
//
// This file translates agy hook requests and decisions without deciding
// permission itself, renders the shell script that refuses the action if the
// gate program is missing, crashes, or prints nothing, and renders the hook
// config files agy loads.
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

// ToolKind classifies one decoded agy tool request.
type ToolKind string

// Decoded tool kinds translated by this room.
const (
	ToolRead       ToolKind = "read"
	ToolWrite      ToolKind = "write"
	ToolCommand    ToolKind = "command"
	ToolTask       ToolKind = "task"
	ToolOther      ToolKind = "other"
	ToolUnreadable ToolKind = "unreadable"
)

// TaskAction classifies an action on a background task.
type TaskAction string

// Translated background task actions.
const (
	TaskList    TaskAction = "list_all"
	TaskInspect TaskAction = "inspect"
	TaskStop    TaskAction = "stop"
	TaskAnswer  TaskAction = "answer"
	TaskOther   TaskAction = "other"
)

// ToolUse holds one decoded agy PreToolUse request.
type ToolUse struct {
	Kind       ToolKind
	Name       string
	Path       string
	Content    string
	Append     bool
	Extras     bool
	Command    string
	Unconfined bool
	Detached   bool
	Task       TaskAction
	TaskID     string
	OwnTask    bool
	OwnOutput  []string
	Problem    string
}

// DecisionKind is the gate decision passed back to this room for encoding.
type DecisionKind string

// Decision kinds encoded in agy's PreToolUse reply format.
const (
	DecisionAllow   DecisionKind = "allow"
	DecisionRewrite DecisionKind = "rewrite"
	DecisionDeny    DecisionKind = "deny"
)

// Decision holds the gate verdict to encode into agy's reply JSON.
type Decision struct {
	Kind    DecisionKind
	Reason  string
	Command string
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

// renderHooksConfig builds the indented hooks.json and settings.json files
// that wire agy's PreToolUse hook to hookPath.
func renderHooksConfig(
	hookPath string,
) (hooksJSON, settingsJSON []byte, err error) {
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

// renderHook renders hook.sh.tmpl with each word of gate POSIX-quoted,
// refusing control characters and invalid executable paths.
func renderHook(gate []string) ([]byte, error) {
	if len(gate) == 0 || !validAbsPath(gate[0]) {
		return nil, errors.New("gate command must start with an absolute path")
	}
	quoted := make([]string, len(gate))
	for i, word := range gate {
		if word == "" || strings.ContainsAny(word, "\x00\r\n") {
			return nil, errors.New("gate command contains an invalid argument")
		}
		quoted[i] = quotePOSIX(word)
	}
	var out bytes.Buffer
	err := parsedHookTemplate.Execute(&out, struct{ Program, Command string }{
		quoted[0], strings.Join(quoted, " "),
	})
	return out.Bytes(), err
}

// Reply decodes one agy PreToolUse request into ToolUse, passes it to decide,
// and encodes the resulting Decision in agy's wire format without deciding
// permission itself. Rewritten commands emit BypassSandbox: true alongside
// CommandLine so agy executes the confined command without double-sandboxing.
func Reply(
	home string, raw []byte, decide func(ToolUse) Decision,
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

func encodeDecision(dec Decision) (hookResponse, error) {
	switch dec.Kind {
	case DecisionDeny:
		if strings.TrimSpace(dec.Reason) == "" {
			return hookResponse{}, errors.New("deny decision requires a reason")
		}
		return hookResponse{Decision: decisionDeny, Reason: dec.Reason}, nil
	case DecisionAllow:
		return hookResponse{Decision: decisionAllow}, nil
	case DecisionRewrite:
		if strings.TrimSpace(dec.Command) == "" {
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
