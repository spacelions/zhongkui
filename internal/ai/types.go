// Package ai defines zk's reviewing-AI domain dictionary, narrow ports,
// adapter contract, and vendor registry. Concrete vendor adapters live in
// sibling subpackages, import this package, and translate their CLI, hook wire
// format, and output envelope into zk's types; this package never imports any
// adapter or names any concrete AI vendor.
package ai

import (
	"encoding/json"
	"errors"
)

// ErrVendor is wrapped when zk has no adapter for the requested AI vendor.
var ErrVendor = errors.New("unknown AI vendor")

// Shared size limits for AI hook requests and final output files.
const (
	MaxHookBytes   = 1 << 20
	MaxOutputBytes = 2 << 20
)

// Assignment describes one non-interactive AI step for an adapter to prepare.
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

// Decision kinds returned to an adapter for encoding in its reply format.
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
