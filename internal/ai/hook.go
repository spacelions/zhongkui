// hook.go defines zk's hook request size limit, decoded tool-use types, and
// gate decision types exchanged across AI vendors.

package ai

// MaxHookBytes is the shared size limit for AI hook requests.
const MaxHookBytes = 1 << 20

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
