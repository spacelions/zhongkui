// permission.go decides whether one reviewer tool request stays within the
// fixed scope of a review run. It allows only regular-file reads under the
// permitted folders, shell commands rewritten through the run's confined
// runner, listing or stopping the run's own background tasks, and writing
// the finished result file. It reads no files itself: the caller checks paths
// on disk first and passes the facts here.

package check

import "strings"

// ToolKind is the normalized category of a reviewer tool request.
type ToolKind string

const (
	// ToolRead reads a file.
	ToolRead ToolKind = "read"
	// ToolCommand runs a shell command.
	ToolCommand ToolKind = "command"
	// ToolTask lists, inspects, or stops a background task.
	ToolTask ToolKind = "task"
	// ToolHandIn writes the reviewer's result form.
	ToolHandIn ToolKind = "hand_in"
	// ToolOther is any other tool request.
	ToolOther ToolKind = "other"
)

// RootKind names which permitted read root contains a resolved file.
type RootKind string

const (
	// RootNone means the path did not resolve inside any permitted root.
	RootNone RootKind = ""
	// RootCheckout is the run's isolated pull request checkout.
	RootCheckout RootKind = "checkout"
	// RootMaterial is the run's supplied review material.
	RootMaterial RootKind = "material"
	// RootOwnOutput is this conversation's own long tool output.
	RootOwnOutput RootKind = "own_output"
)

// TaskAction is an action on the reviewer's background tasks.
type TaskAction string

const (
	// TaskList lists tasks owned by this run.
	TaskList TaskAction = "list"
	// TaskStatus inspects one task owned by this run.
	TaskStatus TaskAction = "status"
	// TaskKill stops one task owned by this run.
	TaskKill TaskAction = "kill"
	// TaskInput sends input to a running task, which is forbidden.
	TaskInput TaskAction = "send_input"
)

// PermissionKind is the outcome of a permission check.
type PermissionKind string

const (
	// PermissionAllow lets the tool call proceed unchanged.
	PermissionAllow PermissionKind = "allow"
	// PermissionRewrite routes a command through the confined runner.
	PermissionRewrite PermissionKind = "rewrite"
	// PermissionDeny refuses the tool call with an explanation.
	PermissionDeny PermissionKind = "deny"
)

// PermissionScope is the fixed scope granted to one review run.
type PermissionScope struct {
	// TryScript is the absolute path to this run's confined runner.
	TryScript string
	// AllowCheckout permits regular-file reads under the checkout root.
	AllowCheckout bool
	// AllowMaterial permits regular-file reads under the material root.
	AllowMaterial bool
	// AllowOwnOutput permits regular-file reads under own long output.
	AllowOwnOutput bool
	// AllowHandIn permits writing the complete result to the pinned path.
	AllowHandIn bool
}

// ToolRequest holds the normalized facts of one reviewer tool call, with any
// file paths already resolved through permitted roots by the caller.
type ToolRequest struct {
	Kind                 ToolKind
	ToolName             string
	ConversationMismatch bool
	PromptRequested      bool

	ReadRoot         RootKind
	ReadPath         string
	ReadRegular      bool
	ReadDeniedReason string

	CommandLine   string
	BypassSandbox bool
	IsDaemon      bool

	TaskAction TaskAction
	TaskID     string
	TaskOwned  bool

	HandInTargetMatch  bool
	HandInAppend       bool
	HandInArtifactMeta bool
	HandInDeniedReason string
}

// PermissionDecision is the pure result of Permission.
type PermissionDecision struct {
	Kind      PermissionKind
	Reason    string
	TryScript string
}

// Permission checks req against scope and returns whether the step is allowed,
// must be rewritten through the confined runner, or is denied.
func Permission(scope PermissionScope, req ToolRequest) PermissionDecision {
	if req.ConversationMismatch {
		return deny("request belongs to a different conversation")
	}
	if req.PromptRequested {
		return deny("permission prompts are not allowed")
	}
	switch req.Kind {
	case ToolRead:
		return checkRead(scope, req)
	case ToolCommand:
		return checkCommand(scope, req)
	case ToolTask:
		return checkTask(req)
	case ToolHandIn:
		return checkHandIn(scope, req)
	default:
		return denyTool(req.ToolName)
	}
}

func checkRead(scope PermissionScope, req ToolRequest) PermissionDecision {
	if !rootAllowed(scope, req.ReadRoot) {
		if req.ReadDeniedReason != "" {
			return deny(req.ReadDeniedReason)
		}
		return deny("read target is outside the permitted roots")
	}
	if req.ReadDeniedReason != "" {
		return deny(req.ReadDeniedReason)
	}
	if !req.ReadRegular || req.ReadPath == "" {
		return deny("read target is not a regular file inside a permitted root")
	}
	return PermissionDecision{Kind: PermissionAllow}
}

func rootAllowed(scope PermissionScope, root RootKind) bool {
	switch root {
	case RootCheckout:
		return scope.AllowCheckout
	case RootMaterial:
		return scope.AllowMaterial
	case RootOwnOutput:
		return scope.AllowOwnOutput
	default:
		return false
	}
}

func checkCommand(scope PermissionScope, req ToolRequest) PermissionDecision {
	switch {
	case req.BypassSandbox:
		return deny("commands may not bypass confinement")
	case req.IsDaemon:
		return deny("background daemon commands are not allowed")
	case strings.TrimSpace(req.CommandLine) == "":
		return deny("command is empty")
	case strings.ContainsRune(req.CommandLine, 0):
		return deny("command contains a NUL byte")
	case !validRunnerPath(scope.TryScript):
		return deny("confined runner is not configured")
	default:
		return PermissionDecision{
			Kind:      PermissionRewrite,
			TryScript: scope.TryScript,
		}
	}
}

func checkTask(req ToolRequest) PermissionDecision {
	switch req.TaskAction {
	case TaskList:
		if req.TaskID != "" {
			return deny("listing tasks takes no task ID")
		}
		if !req.TaskOwned {
			return deny("task list is outside this run")
		}
		return PermissionDecision{Kind: PermissionAllow}
	case TaskStatus, TaskKill:
		if strings.TrimSpace(req.TaskID) == "" {
			return deny("task action requires a task ID")
		}
		if !req.TaskOwned {
			return deny("task does not belong to this run")
		}
		return PermissionDecision{Kind: PermissionAllow}
	case TaskInput:
		return deny("sending input to a running task is not allowed")
	default:
		return deny("task action is not allowed")
	}
}

func checkHandIn(scope PermissionScope, req ToolRequest) PermissionDecision {
	switch {
	case !scope.AllowHandIn:
		return deny("hand-in target is not configured")
	case req.HandInAppend:
		return deny("hand-in must write the complete result, not append")
	case req.HandInArtifactMeta:
		return deny("hand-in may not set artifact metadata")
	case req.HandInDeniedReason != "":
		return deny(req.HandInDeniedReason)
	case !req.HandInTargetMatch:
		return deny("writes are only allowed to the pinned result file")
	default:
		return PermissionDecision{Kind: PermissionAllow}
	}
}

func validRunnerPath(path string) bool {
	return len(path) >= 2 && path[0] == '/' &&
		!strings.ContainsAny(path, "\x00\r\n")
}

func denyTool(name string) PermissionDecision {
	if name == "" {
		return deny("tool is not allowed")
	}
	return deny("tool " + name + " is not allowed")
}

func deny(reason string) PermissionDecision {
	return PermissionDecision{Kind: PermissionDeny, Reason: reason}
}
