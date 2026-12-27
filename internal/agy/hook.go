// Package agy talks to Antigravity's CLI (agy). In this layer it strictly
// decodes PreToolUse hook payloads, builds and verifies hook responses
// (including exact POSIX single-quoted command rewrites), and renders the
// fail-closed shell wrapper that invokes zk's gate helper.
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

// Tool names in agy's PreToolUse wire protocol.
const (
	ToolReadFile        = "read_file"
	ToolRunCommand      = "run_command"
	ToolManageTask      = "manage_task"
	ToolWriteFile       = "write_file"
	hookEventPreToolUse = "PreToolUse"
	decisionAllow       = "allow"
	decisionDeny        = "deny"
)

// ResponseKind is the verified outcome of a PreToolUse hook reply.
type ResponseKind string

const (
	// ResponseAllow allows a non-command tool call without rewriting it.
	ResponseAllow ResponseKind = "allow"
	// ResponseRewrite allows run_command only with an exact CommandLine rewrite.
	ResponseRewrite ResponseKind = "rewrite"
	// ResponseDeny refuses the tool call with a nonempty reason.
	ResponseDeny ResponseKind = "deny"
)

// HookRequest is a strictly decoded agy PreToolUse hook input.
type HookRequest struct {
	ConversationID, TranscriptPath, ArtifactDirectoryPath string
	ModelName, LastUserInput, CWD, ToolCallID, ToolName   string
	WorkspacePaths                                        []string
	StepIdx                                               int
	Path, Content                                         string
	Overwrite, Append, HasArtifactMetadata                bool
	CommandLine                                           string
	BypassSandbox, IsDaemon                               bool
	TaskAction, TaskID, TaskInput                         string
}

// ResponseSpec describes the expected hook response for a decoded request.
type ResponseSpec struct {
	Kind      ResponseKind
	Reason    string
	TryScript string
}

// HookConfig supplies the pinned absolute paths embedded into hook.sh.
type HookConfig struct {
	ZKPath, PolicyPath string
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

// QuotePOSIX returns s wrapped in POSIX single quotes, escaping embedded
// single quotes. It rejects NUL bytes.
func QuotePOSIX(s string) (string, error) {
	if strings.ContainsRune(s, 0) {
		return "", errors.New("value contains a NUL byte")
	}
	return quotePOSIX(s), nil
}

func quotePOSIX(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// RewriteCommand builds '<tryPath>' -- '<commandLine>' for the confined runner.
func RewriteCommand(tryPath, commandLine string) (string, error) {
	if !validAbsPath(tryPath) {
		return "", errors.New("runner path must be a valid absolute path")
	}
	if strings.TrimSpace(commandLine) == "" {
		return "", errors.New("command line must not be empty")
	}
	cmd, err := QuotePOSIX(commandLine)
	if err != nil {
		return "", err
	}
	return quotePOSIX(tryPath) + " -- " + cmd, nil
}

// DecodeRequest strictly decodes an agy PreToolUse hook JSON payload. Even on
// error, HookRequest.ToolName is populated when a valid tool name was present.
func DecodeRequest(raw []byte) (HookRequest, error) {
	var env struct {
		ConversationID        string          `json:"conversationId"`
		WorkspacePaths        []string        `json:"workspacePaths"`
		TranscriptPath        string          `json:"transcriptPath"`
		ArtifactDirectoryPath string          `json:"artifactDirectoryPath"`
		ModelName             string          `json:"modelName"`
		LastUserInput         string          `json:"lastUserInput"`
		HookEventName         string          `json:"hookEventName"`
		CWD                   string          `json:"cwd"`
		StepIdx               int             `json:"stepIdx"`
		ToolCall              json.RawMessage `json:"toolCall"`
	}
	fields, err := decodeStruct(raw, []string{
		"conversationId", "workspacePaths", "transcriptPath",
		"artifactDirectoryPath", "modelName", "lastUserInput",
		"hookEventName", "cwd", "stepIdx", "toolCall",
	}, &env)
	if err != nil {
		return HookRequest{}, err
	}
	if _, ok := fields["hookEventName"]; !ok ||
		env.HookEventName != hookEventPreToolUse {
		return HookRequest{}, fmt.Errorf(
			"unsupported hookEventName %q", env.HookEventName,
		)
	}
	if env.StepIdx < 0 {
		return HookRequest{}, errors.New("stepIdx must not be negative")
	}
	req := HookRequest{
		ConversationID:        env.ConversationID,
		WorkspacePaths:        env.WorkspacePaths,
		TranscriptPath:        env.TranscriptPath,
		ArtifactDirectoryPath: env.ArtifactDirectoryPath,
		ModelName:             env.ModelName,
		LastUserInput:         env.LastUserInput,
		CWD:                   env.CWD,
		StepIdx:               env.StepIdx,
	}
	if err := decodeToolCall(fields["toolCall"], &req); err != nil {
		return req, err
	}
	return req, nil
}

// BuildDeny builds and verifies a refusal response with reason.
func BuildDeny(reason string) ([]byte, error) {
	return BuildResponse(HookRequest{}, ResponseSpec{
		Kind: ResponseDeny, Reason: reason,
	})
}

// BuildResponse builds a PreToolUse hook JSON response for req and spec and
// verifies the encoded bytes with VerifyResponse before returning them.
func BuildResponse(req HookRequest, spec ResponseSpec) ([]byte, error) {
	var payload any
	switch spec.Kind {
	case ResponseDeny:
		payload = struct {
			Decision string `json:"decision"`
			Reason   string `json:"reason"`
		}{decisionDeny, spec.Reason}
	case ResponseAllow:
		payload = struct {
			Decision string `json:"decision"`
		}{decisionAllow}
	case ResponseRewrite:
		rewritten, err := RewriteCommand(spec.TryScript, req.CommandLine)
		if err != nil {
			return nil, err
		}
		payload = struct {
			Decision  string            `json:"decision"`
			Overwrite map[string]string `json:"overwrite"`
		}{decisionAllow, map[string]string{"CommandLine": rewritten}}
	default:
		return nil, fmt.Errorf("unknown response kind %q", spec.Kind)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(payload)
	raw := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	if err == nil {
		raw, err = VerifyResponse(req, spec, raw)
	}
	return raw, err
}

// VerifyResponse strictly validates raw hook response JSON against req and
// spec, rejecting empty objects, invalid JSON, duplicate/unknown keys,
// permission prompts, bare command allows, false read claims, and mutated or
// extra rewrites.
func VerifyResponse(
	req HookRequest, spec ResponseSpec, raw []byte,
) ([]byte, error) {
	var reply struct {
		Decision  string          `json:"decision"`
		Reason    string          `json:"reason"`
		Overwrite json.RawMessage `json:"overwrite"`
	}
	fields, err := decodeStruct(raw, []string{
		"decision", "reason", "overwrite",
	}, &reply)
	if err != nil {
		return nil, err
	}
	if _, ok := fields["decision"]; !ok {
		return nil, errors.New("missing required key \"decision\"")
	}
	_, hasOverwrite := fields["overwrite"]
	switch spec.Kind {
	case ResponseDeny:
		if reply.Decision != decisionDeny || hasOverwrite ||
			strings.TrimSpace(reply.Reason) == "" {
			return nil, errors.New("invalid deny hook response")
		}
	case ResponseAllow:
		if err := checkAllowReply(req, reply.Decision, hasOverwrite); err != nil {
			return nil, err
		}
	case ResponseRewrite:
		err := checkRewrite(req, spec, reply.Decision, reply.Overwrite)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unknown response kind %q", spec.Kind)
	}
	return raw, nil
}

func checkAllowReply(
	req HookRequest, decision string, hasOverwrite bool,
) error {
	if decision != decisionAllow || hasOverwrite {
		return errors.New("invalid allow hook response")
	}
	if req.ToolName != ToolReadFile &&
		req.ToolName != ToolManageTask &&
		req.ToolName != ToolWriteFile {
		return fmt.Errorf("tool %q cannot be allowed", req.ToolName)
	}
	return nil
}

func checkRewrite(
	req HookRequest, spec ResponseSpec, decision string, raw json.RawMessage,
) error {
	if decision != decisionAllow || req.ToolName != ToolRunCommand ||
		len(raw) == 0 {
		return errors.New("invalid command rewrite response")
	}
	var over struct {
		CommandLine string `json:"CommandLine"`
	}
	fields, err := decodeStruct(raw, []string{"CommandLine"}, &over)
	if err != nil {
		return fmt.Errorf("overwrite: %w", err)
	}
	if _, ok := fields["CommandLine"]; !ok {
		return errors.New("overwrite missing CommandLine")
	}
	want, err := RewriteCommand(spec.TryScript, req.CommandLine)
	if err != nil {
		return err
	}
	if over.CommandLine != want {
		return errors.New("overwrite CommandLine does not match confined runner")
	}
	return nil
}

func validAbsPath(path string) bool {
	return len(path) >= 2 && path[0] == '/' &&
		!strings.ContainsAny(path, "\x00\r\n")
}
