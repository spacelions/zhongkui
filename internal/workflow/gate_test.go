package workflow

import (
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/check"
)

func TestDecideGate(t *testing.T) {
	scope := check.PermissionScope{
		TryScript:      "/run/try.sh",
		AllowCheckout:  true,
		AllowMaterial:  true,
		AllowOwnOutput: true,
		AllowHandIn:    true,
	}

	readDec := DecideGate(GateInput{
		Scope: scope,
		Tool: check.ToolRequest{
			Kind: check.ToolRead, ReadRoot: check.RootCheckout,
			ReadPath: "main.go", ReadRegular: true,
		},
	})
	if readDec.Kind != check.PermissionAllow || readDec.Result != nil {
		t.Fatalf("read decision = %+v, want allow", readDec)
	}

	cmdDec := DecideGate(GateInput{
		Scope: scope,
		Tool: check.ToolRequest{
			Kind: check.ToolCommand, CommandLine: "go test ./...",
		},
	})
	if cmdDec.Kind != check.PermissionRewrite ||
		cmdDec.TryScript != "/run/try.sh" {
		t.Fatalf("command decision = %+v, want rewrite", cmdDec)
	}

	deniedWrite := DecideGate(GateInput{
		Scope:         scope,
		Tool:          check.ToolRequest{Kind: check.ToolHandIn},
		Form:          securitySpec(),
		HandInContent: []byte(validSecurityJSON()),
	})
	if deniedWrite.Kind != check.PermissionDeny {
		t.Fatalf("unpinned write decision = %+v, want deny", deniedWrite)
	}

	badHandIn := DecideGate(GateInput{
		Scope: scope,
		Tool: check.ToolRequest{
			Kind: check.ToolHandIn, HandInTargetMatch: true,
		},
		Form:          securitySpec(),
		HandInContent: []byte(`{"form":"zk security review"}`),
	})
	if badHandIn.Kind != check.PermissionDeny ||
		!strings.Contains(badHandIn.Reason, "invalid result form:") {
		t.Fatalf("bad hand-in = %+v, want deny with form reason", badHandIn)
	}

	goodHandIn := DecideGate(GateInput{
		Scope: scope,
		Tool: check.ToolRequest{
			Kind: check.ToolHandIn, HandInTargetMatch: true,
		},
		Form:          securitySpec(),
		HandInContent: []byte(validSecurityJSON()),
	})
	if goodHandIn.Kind != check.PermissionAllow || goodHandIn.Result == nil ||
		goodHandIn.Result.Verdict != VerdictNothingMustChange {
		t.Fatalf("good hand-in = %+v, want allow with result", goodHandIn)
	}
}
