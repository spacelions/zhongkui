// Package ai defines the shared interface and types for outside AI review
// tools, and provides shared path, file, and JSON helpers for vendor
// subpackages. A vendor describes the command to run and never starts it. The
// root package never imports concrete vendor subpackages.
package ai

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
)

// Shared output file name and size limits for AI reviews and hooks.
const (
	OutFile        = "out.json"
	MaxHookBytes   = 1 << 20
	MaxOutputBytes = 2 << 20

	systemPath = "/usr/bin:/bin:/usr/sbin:/sbin"
)

// Vendor talks to one outside AI review tool, handling its CLI flags, hook
// wire format, and final JSON output.
type Vendor interface {
	Name() string
	FindProgram() (string, error)
	ConversationOutputRoot(home string) string
	RenderHook(cfg HookConfig) ([]byte, error)
	RenderHooksConfig(hookPath string) (hooksJSON, settingsJSON []byte, err error)
	DecodeHookRequest(raw []byte) (HookRequest, error)
	BuildHookResponse(req HookRequest, spec ResponseSpec) ([]byte, error)
	ValidateInvocation(inv Invocation) error
	Command(inv Invocation) (Command, error)
	ReadOutput(outputDir string) (Output, error)
}

// Invocation describes one non-interactive AI review run.
type Invocation struct {
	Program, Model, Workspace, SettingsFile, SchemaFile string
	Prompt, Home, TmpDir                                string
	ExtraPathDirs                                       []string
}

// Command describes the executable, arguments, working directory, and
// explicit environment to launch for one AI invocation.
type Command struct {
	Program string
	Args    []string
	Dir     string
	Env     []string
}

// Output is the final JSON envelope emitted by a non-interactive AI review.
type Output struct {
	ConversationID   string          `json:"conversation_id"`
	Status           string          `json:"status"`
	Error            string          `json:"error"`
	Response         string          `json:"response"`
	StructuredOutput json.RawMessage `json:"structured_output"`
}

// Succeeded reports whether the AI output envelope reported a clean success.
func (o Output) Succeeded() bool {
	return o.Status == "SUCCESS" && o.Error == ""
}

// HookTool classifies a decoded PreToolUse tool request across AI vendors.
type HookTool string

// Normalized tool kinds handled by zk's per-step gate.
const (
	HookToolOther   HookTool = ""
	HookToolRead    HookTool = "read"
	HookToolCommand HookTool = "command"
	HookToolTask    HookTool = "task"
	HookToolWrite   HookTool = "write"
)

// HookRequest holds the decoded PreToolUse hook fields used by zk's gate.
type HookRequest struct {
	ConversationID, ArtifactDirectoryPath string
	Tool                                  HookTool
	ToolName, Path, Content               string
	CommandLine, TaskAction, TaskID       string
	Append, HasArtifactMetadata           bool
	BypassSandbox, IsDaemon               bool
}

// ResponseKind is the outcome of a PreToolUse hook reply.
type ResponseKind string

// Response kinds emitted in PreToolUse hook replies.
const (
	ResponseAllow   ResponseKind = "allow"
	ResponseRewrite ResponseKind = "rewrite"
	ResponseDeny    ResponseKind = "deny"
)

// ResponseSpec describes the hook response to emit for a decoded request.
type ResponseSpec struct {
	Kind              ResponseKind
	Reason, TryScript string
}

// HookConfig supplies the pinned absolute paths embedded into a hook script.
type HookConfig struct {
	ZKPath, PolicyPath string
}

// ValidAbsPath reports whether path is a non-root absolute path without
// control characters that could split shell lines or arguments.
func ValidAbsPath(path string) bool {
	return len(path) >= 2 && path[0] == '/' &&
		!strings.ContainsAny(path, "\x00\r\n")
}

// QuotePOSIX wraps s in POSIX single quotes so shell metacharacters stay data.
func QuotePOSIX(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// BuildPath builds a deduplicated PATH starting with programDir, then extra,
// then standard system directories.
func BuildPath(programDir string, extra []string) string {
	dirs := slices.Concat(
		[]string{programDir}, extra, strings.Split(systemPath, ":"),
	)
	var parts []string
	for _, dir := range dirs {
		if dir != "" && !slices.Contains(parts, dir) {
			parts = append(parts, dir)
		}
	}
	return strings.Join(parts, ":")
}

// ReadPrivateFile reads at most limit bytes of name inside dir via os.OpenRoot.
func ReadPrivateFile(dir, name string, limit int64) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, errors.Join(err, root.Close())
	}
	data, readErr := io.ReadAll(io.LimitReader(file, limit))
	return data, errors.Join(readErr, file.Close(), root.Close())
}

// DecodeOneObject parses a single JSON object of at most limit bytes into T.
// When strict is true, unknown fields are rejected.
func DecodeOneObject[T any](
	data []byte, limit int, strict bool,
) (T, error) {
	var zero T
	if len(data) > limit {
		return zero, errors.New("exceeds size limit")
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return zero, errors.New("not a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if strict {
		dec.DisallowUnknownFields()
	}
	var value T
	if err := dec.Decode(&value); err != nil {
		return zero, err
	}
	if !errors.Is(dec.Decode(new(any)), io.EOF) {
		return zero, errors.New("trailing data")
	}
	return value, nil
}
