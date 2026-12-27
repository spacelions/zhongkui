// Package agy talks to Antigravity's CLI (agy). In this layer it strictly
// decodes PreToolUse hook payloads, builds hook responses (including exact
// POSIX single-quoted command rewrites with BypassSandbox), and renders the
// fail-closed shell wrapper that invokes zk's gate helper.
package agy

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

type hookEnvelope struct {
	ConversationID        string        `json:"conversationId"`
	WorkspacePaths        []string      `json:"workspacePaths"`
	TranscriptPath        string        `json:"transcriptPath"`
	ArtifactDirectoryPath string        `json:"artifactDirectoryPath"`
	ModelName             string        `json:"modelName"`
	LastUserInput         string        `json:"lastUserInput"`
	HookEventName         string        `json:"hookEventName"`
	CWD                   string        `json:"cwd"`
	StepIdx               int           `json:"stepIdx"`
	ToolCall              *hookToolCall `json:"toolCall"`
}

type hookToolCall struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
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

// DecodeRequest strictly decodes an agy PreToolUse hook JSON payload. Even on
// error, HookRequest.ToolName is populated when a valid tool name was present.
func DecodeRequest(raw []byte) (HookRequest, error) {
	if len(raw) > MaxHookBytes {
		return HookRequest{}, errors.New("tool request exceeds 1 MiB limit")
	}
	var env hookEnvelope
	if err := decodeStrictJSON(raw, &env); err != nil {
		return HookRequest{}, err
	}
	if env.HookEventName != hookEventPreToolUse || env.StepIdx < 0 ||
		env.ToolCall == nil {
		return HookRequest{}, errors.New("invalid PreToolUse hook envelope")
	}
	req := HookRequest{
		ConversationID:        env.ConversationID,
		ArtifactDirectoryPath: env.ArtifactDirectoryPath,
		ToolName:              env.ToolCall.Name,
	}
	return req, decodeToolArgs(env.ToolCall, &req)
}

func decodeToolArgs(tc *hookToolCall, req *HookRequest) error {
	if strings.TrimSpace(tc.Name) == "" {
		return errors.New("toolCall: name must not be empty")
	}
	if len(tc.Args) == 0 ||
		bytes.Equal(bytes.TrimSpace(tc.Args), []byte("null")) {
		return errors.New(`toolCall: missing required key "args"`)
	}
	switch tc.Name {
	case ToolReadFile:
		return decodeReadArgs(tc.Args, req)
	case ToolRunCommand:
		return decodeCommandArgs(tc.Args, req)
	case ToolManageTask:
		return decodeTaskArgs(tc.Args, req)
	case ToolWriteFile:
		return decodeWriteArgs(tc.Args, req)
	default:
		return fmt.Errorf("tool %q is not permitted", tc.Name)
	}
}

func decodeReadArgs(raw json.RawMessage, req *HookRequest) error {
	var a struct {
		Path                           string
		StartLine, EndLine, ByteOffset int
	}
	if err := decodeStrictJSON(raw, &a); err != nil {
		return fmt.Errorf("read_file args: %w", err)
	}
	if strings.TrimSpace(a.Path) == "" {
		return errors.New("read_file args: Path must not be empty")
	}
	req.Path = a.Path
	return nil
}

func decodeCommandArgs(raw json.RawMessage, req *HookRequest) error {
	var a struct {
		CommandLine                                   string
		ToolSummary                                   string `json:"toolSummary"`
		WaitMsBeforeAsync, NotificationTimeoutSeconds int
		BypassSandbox, IsDaemon                       bool
	}
	if err := decodeStrictJSON(raw, &a); err != nil {
		return fmt.Errorf("run_command args: %w", err)
	}
	if strings.TrimSpace(a.CommandLine) == "" {
		return errors.New("run_command args: CommandLine must not be empty")
	}
	req.CommandLine = a.CommandLine
	req.BypassSandbox, req.IsDaemon = a.BypassSandbox, a.IsDaemon
	return nil
}

func decodeTaskArgs(raw json.RawMessage, req *HookRequest) error {
	var a struct {
		Action, Input string
		TaskID        string `json:"TaskId"`
	}
	if err := decodeStrictJSON(raw, &a); err != nil {
		return fmt.Errorf("manage_task args: %w", err)
	}
	if strings.TrimSpace(a.Action) == "" {
		return errors.New("manage_task args: Action must not be empty")
	}
	req.TaskAction, req.TaskID = a.Action, a.TaskID
	return nil
}

func decodeWriteArgs(raw json.RawMessage, req *HookRequest) error {
	var a struct {
		Path              string
		Content           *string
		Overwrite, Append bool
		ArtifactMetadata  json.RawMessage
	}
	if err := decodeStrictJSON(raw, &a); err != nil {
		return fmt.Errorf("write_file args: %w", err)
	}
	if strings.TrimSpace(a.Path) == "" {
		return errors.New("write_file args: Path must not be empty")
	}
	if a.Content == nil {
		return errors.New(`write_file args: missing required key "Content"`)
	}
	req.Path, req.Content, req.Append = a.Path, *a.Content, a.Append
	req.HasArtifactMetadata = len(a.ArtifactMetadata) > 0
	return nil
}

func decodeStrictJSON(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after JSON object")
	}
	return nil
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
