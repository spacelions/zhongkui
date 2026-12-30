package check

import (
	"strings"
	"testing"
)

func fullScope() PermissionScope {
	return PermissionScope{
		TryScript:      "/run/try.sh",
		AllowOwnOutput: true,
	}
}

func TestPermissionAllowed(t *testing.T) {
	scope := fullScope()
	cases := map[string]struct {
		req      ToolRequest
		wantKind PermissionKind
		wantTry  string
	}{
		"read checkout": {
			req: ToolRequest{
				Kind: ToolRead, ReadRoot: RootCheckout,
				ReadPath: "main.go", ReadRegular: true,
			},
			wantKind: PermissionAllow,
		},
		"read material": {
			req: ToolRequest{
				Kind: ToolRead, ReadRoot: RootMaterial,
				ReadPath: "diff.patch", ReadRegular: true,
			},
			wantKind: PermissionAllow,
		},
		"read own output": {
			req: ToolRequest{
				Kind: ToolRead, ReadRoot: RootOwnOutput,
				ReadPath: "steps/1/output.txt", ReadRegular: true,
			},
			wantKind: PermissionAllow,
		},
		"command rewrites to runner": {
			req: ToolRequest{
				Kind: ToolCommand, CommandLine: "go test ./...",
			},
			wantKind: PermissionRewrite,
			wantTry:  "/run/try.sh",
		},
		"task list": {
			req: ToolRequest{
				Kind: ToolTask, TaskAction: TaskList, TaskOwned: true,
			},
			wantKind: PermissionAllow,
		},
		"task inspect": {
			req: ToolRequest{
				Kind: ToolTask, TaskAction: TaskInspect,
				TaskID: "t1", TaskOwned: true,
			},
			wantKind: PermissionAllow,
		},
		"task stop": {
			req: ToolRequest{
				Kind: ToolTask, TaskAction: TaskStop,
				TaskID: "t1", TaskOwned: true,
			},
			wantKind: PermissionAllow,
		},
		"hand-in": {
			req: ToolRequest{
				Kind: ToolHandIn, HandInTargetMatch: true,
			},
			wantKind: PermissionAllow,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := Permission(scope, tc.req)
			if got.Kind != tc.wantKind || got.TryScript != tc.wantTry ||
				got.Reason != "" {
				t.Errorf("Permission = %+v, want kind=%q try=%q",
					got, tc.wantKind, tc.wantTry)
			}
		})
	}
}

func TestPermissionCommandNeverPlainlyAllowed(t *testing.T) {
	scopes := []PermissionScope{
		fullScope(),
		{},
		{TryScript: "rel/try.sh"},
	}
	reqs := []ToolRequest{
		{Kind: ToolCommand, CommandLine: "go test ./..."},
		{Kind: ToolCommand, CommandLine: "ls", Unconfined: true},
		{Kind: ToolCommand, CommandLine: "ls", Detached: true},
		{Kind: ToolCommand, CommandLine: ""},
	}
	for _, scope := range scopes {
		for _, req := range reqs {
			got := Permission(scope, req)
			if got.Kind == PermissionAllow {
				t.Fatalf("Permission(%+v, %+v) returned plain allow", scope, req)
			}
		}
	}
}

func TestPermissionDenied(t *testing.T) {
	scope := fullScope()
	noScope := PermissionScope{}
	cases := map[string]struct {
		scope   PermissionScope
		req     ToolRequest
		wantSub string
	}{
		"read outside root default reason": {
			scope:   scope,
			req:     ToolRequest{Kind: ToolRead, ReadRoot: RootNone},
			wantSub: "outside the permitted roots",
		},
		"read outside root custom reason": {
			scope: scope,
			req: ToolRequest{
				Kind: ToolRead, ReadRoot: RootNone,
				ReadDeniedReason: "symlink escape",
			},
			wantSub: "symlink escape",
		},
		"read disabled own output": {
			scope: noScope,
			req: ToolRequest{
				Kind: ToolRead, ReadRoot: RootOwnOutput,
				ReadPath: "long.txt", ReadRegular: true,
			},
			wantSub: "outside the permitted roots",
		},
		"read denied reason on allowed root": {
			scope: scope,
			req: ToolRequest{
				Kind: ToolRead, ReadRoot: RootCheckout,
				ReadDeniedReason: "not regular",
			},
			wantSub: "not regular",
		},
		"read non-regular": {
			scope: scope,
			req: ToolRequest{
				Kind: ToolRead, ReadRoot: RootCheckout,
				ReadPath: "dir", ReadRegular: false,
			},
			wantSub: "not a regular file",
		},
		"read empty path": {
			scope: scope,
			req: ToolRequest{
				Kind: ToolRead, ReadRoot: RootCheckout, ReadRegular: true,
			},
			wantSub: "not a regular file",
		},
		"command unconfined": {
			scope: scope,
			req: ToolRequest{
				Kind: ToolCommand, CommandLine: "ls", Unconfined: true,
			},
			wantSub: "bypass confinement",
		},
		"command detached": {
			scope: scope,
			req: ToolRequest{
				Kind: ToolCommand, CommandLine: "ls", Detached: true,
			},
			wantSub: "detached",
		},
		"command empty": {
			scope:   scope,
			req:     ToolRequest{Kind: ToolCommand, CommandLine: "   "},
			wantSub: "empty",
		},
		"command nul": {
			scope:   scope,
			req:     ToolRequest{Kind: ToolCommand, CommandLine: "echo\x00hi"},
			wantSub: "NUL",
		},
		"command missing runner": {
			scope:   noScope,
			req:     ToolRequest{Kind: ToolCommand, CommandLine: "go test"},
			wantSub: "confined runner",
		},
		"command relative runner": {
			scope:   PermissionScope{TryScript: "try.sh"},
			req:     ToolRequest{Kind: ToolCommand, CommandLine: "go test"},
			wantSub: "confined runner",
		},
		"command newline runner": {
			scope:   PermissionScope{TryScript: "/run/try.sh\n"},
			req:     ToolRequest{Kind: ToolCommand, CommandLine: "go test"},
			wantSub: "confined runner",
		},
		"command double slash runner": {
			scope:   PermissionScope{TryScript: "//"},
			req:     ToolRequest{Kind: ToolCommand, CommandLine: "go test"},
			wantSub: "confined runner",
		},
		"command dot root runner": {
			scope:   PermissionScope{TryScript: "/."},
			req:     ToolRequest{Kind: ToolCommand, CommandLine: "go test"},
			wantSub: "confined runner",
		},
		"command dotdot root runner": {
			scope:   PermissionScope{TryScript: "/a/.."},
			req:     ToolRequest{Kind: ToolCommand, CommandLine: "go test"},
			wantSub: "confined runner",
		},
		"task list with ID": {
			scope: scope,
			req: ToolRequest{
				Kind: ToolTask, TaskAction: TaskList,
				TaskID: "t1", TaskOwned: true,
			},
			wantSub: "no task ID",
		},
		"task list unowned": {
			scope:   scope,
			req:     ToolRequest{Kind: ToolTask, TaskAction: TaskList},
			wantSub: "outside this run",
		},
		"task inspect missing ID": {
			scope: scope,
			req: ToolRequest{
				Kind: ToolTask, TaskAction: TaskInspect, TaskOwned: true,
			},
			wantSub: "requires a task ID",
		},
		"task stop unowned": {
			scope: scope,
			req: ToolRequest{
				Kind: ToolTask, TaskAction: TaskStop, TaskID: "other",
			},
			wantSub: "does not belong",
		},
		"task answer": {
			scope: scope,
			req: ToolRequest{
				Kind: ToolTask, TaskAction: TaskAnswer,
				TaskID: "t1", TaskOwned: true,
			},
			wantSub: "sending input",
		},
		"task other action": {
			scope: scope,
			req: ToolRequest{
				Kind: ToolTask, TaskAction: TaskOther,
				TaskID: "t1", TaskOwned: true,
			},
			wantSub: "not allowed",
		},
		"task unknown action": {
			scope: scope,
			req: ToolRequest{
				Kind: ToolTask, TaskAction: TaskAction("resume"),
				TaskID: "t1", TaskOwned: true,
			},
			wantSub: "not allowed",
		},
		"hand-in append": {
			scope: scope,
			req: ToolRequest{
				Kind: ToolHandIn, HandInTargetMatch: true, HandInAppend: true,
			},
			wantSub: "not append",
		},
		"hand-in extras": {
			scope: scope,
			req: ToolRequest{
				Kind: ToolHandIn, HandInTargetMatch: true,
				HandInExtras: true,
			},
			wantSub: "extra metadata",
		},
		"hand-in custom denied reason": {
			scope: scope,
			req: ToolRequest{
				Kind: ToolHandIn, HandInDeniedReason: "target is symlink",
			},
			wantSub: "target is symlink",
		},
		"hand-in wrong target": {
			scope:   scope,
			req:     ToolRequest{Kind: ToolHandIn},
			wantSub: "pinned result file",
		},
		"unreadable with reason": {
			scope: scope,
			req: ToolRequest{
				Kind:             ToolUnreadable,
				UnreadableReason: "duplicate key \"Path\"",
			},
			wantSub: `duplicate key "Path"`,
		},
		"unreadable default reason": {
			scope:   scope,
			req:     ToolRequest{Kind: ToolUnreadable},
			wantSub: "could not be read",
		},
		"other named tool": {
			scope:   scope,
			req:     ToolRequest{Kind: ToolOther, ToolName: "edit_file"},
			wantSub: "tool edit_file is not allowed",
		},
		"unknown unnamed tool": {
			scope:   scope,
			req:     ToolRequest{Kind: ToolKind("mystery")},
			wantSub: "tool is not allowed",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := Permission(tc.scope, tc.req)
			if got.Kind != PermissionDeny ||
				!strings.Contains(got.Reason, tc.wantSub) {
				t.Errorf("Permission = %+v, want deny containing %q",
					got, tc.wantSub)
			}
		})
	}
}
