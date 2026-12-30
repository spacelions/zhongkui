// Package ai defines the shared interface and types for outside AI review
// tools, and provides shared path, file, and JSON helpers for vendor
// subpackages. A vendor describes what to run, translates hook requests and
// decisions, and reads its own report without starting any process.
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

// ErrVendor is wrapped when zk has no tool for the requested AI vendor.
var ErrVendor = errors.New("unknown AI vendor")

// Shared size limits for AI hook requests and final output files.
const (
	MaxHookBytes   = 1 << 20
	MaxOutputBytes = 2 << 20

	systemPath = "/usr/bin:/bin:/usr/sbin:/sbin"
)

// Vendor talks to one outside AI review tool, handling its CLI flags, hook
// wire format, and final report.
type Vendor interface {
	Name() string
	Program(a Assignment) (Program, error)
	Reply(home string, raw []byte, decide func(ToolUse) Decision) ([]byte, error)
	Report(outputDir, fileName string) (Report, error)
}

// Assignment describes one non-interactive AI step for a vendor to prepare.
type Assignment struct {
	Vendor        string
	Model         string
	Instructions  string
	RunDir        string
	WorkDir       string
	Home          string
	TmpDir        string
	ExtraPathDirs []string
	Gate          []string
	Form          []byte
}

// File is one private file that must be written inside RunDir before the AI
// program starts.
type File struct {
	Path       string
	Data       []byte
	Executable bool
}

// Program describes the executable, arguments, working directory, explicit
// environment, and pre-run files needed to start one AI step.
type Program struct {
	Path  string
	Args  []string
	Dir   string
	Env   []string
	Files []File
}

// Report holds what an AI tool reported in its output file, in zk's words.
type Report struct {
	Done    bool
	Failure string
	Result  json.RawMessage
	Session string
}

// ToolKind classifies a decoded tool request across AI vendors.
type ToolKind string

// Normalized tool kinds handled by zk's per-step gate.
const (
	ToolRead       ToolKind = "read"
	ToolWrite      ToolKind = "write"
	ToolCommand    ToolKind = "command"
	ToolTask       ToolKind = "task"
	ToolOther      ToolKind = "other"
	ToolUnreadable ToolKind = "unreadable"
)

// TaskAction classifies an action on a background task across AI vendors.
type TaskAction string

// Normalized background task actions in zk's words.
const (
	TaskList    TaskAction = "list_all"
	TaskInspect TaskAction = "inspect"
	TaskStop    TaskAction = "stop"
	TaskAnswer  TaskAction = "answer"
	TaskOther   TaskAction = "other"
)

// ToolUse holds one decoded tool request translated into zk's words.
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

// DecisionKind is the outcome of zk's gate decision.
type DecisionKind string

// Decision kinds returned to a vendor for encoding in its reply format.
const (
	DecisionAllow   DecisionKind = "allow"
	DecisionRewrite DecisionKind = "rewrite"
	DecisionDeny    DecisionKind = "deny"
)

// Decision holds zk's gate verdict for one ToolUse.
type Decision struct {
	Kind    DecisionKind
	Reason  string
	Command string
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
