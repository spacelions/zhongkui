package check

import (
	"strings"
	"testing"
)

func TestDecideGate(t *testing.T) {
	scope := PermissionScope{
		TryScript:      "/run/try.sh",
		AllowCheckout:  true,
		AllowMaterial:  true,
		AllowOwnOutput: true,
		AllowHandIn:    true,
	}

	readDec := DecideGate(GateInput{
		Scope: scope,
		Tool: ToolRequest{
			Kind: ToolRead, ReadRoot: RootCheckout,
			ReadPath: "main.go", ReadRegular: true,
		},
	})
	if readDec.Kind != PermissionAllow || readDec.Result != nil {
		t.Fatalf("read decision = %+v, want allow", readDec)
	}

	cmdDec := DecideGate(GateInput{
		Scope: scope,
		Tool: ToolRequest{
			Kind: ToolCommand, CommandLine: "go test ./...",
		},
	})
	if cmdDec.Kind != PermissionRewrite ||
		cmdDec.TryScript != "/run/try.sh" {
		t.Fatalf("command decision = %+v, want rewrite", cmdDec)
	}

	deniedWrite := DecideGate(GateInput{
		Scope:         scope,
		Tool:          ToolRequest{Kind: ToolHandIn},
		Form:          securitySpec(),
		HandInContent: []byte(validSecurityJSON()),
	})
	if deniedWrite.Kind != PermissionDeny {
		t.Fatalf("unpinned write decision = %+v, want deny", deniedWrite)
	}

	badHandIn := DecideGate(GateInput{
		Scope: scope,
		Tool: ToolRequest{
			Kind: ToolHandIn, HandInTargetMatch: true,
		},
		Form:          securitySpec(),
		HandInContent: []byte(`{"form":"zk security review"}`),
	})
	if badHandIn.Kind != PermissionDeny ||
		!strings.Contains(badHandIn.Reason, "invalid result form:") {
		t.Fatalf("bad hand-in = %+v, want deny with form reason", badHandIn)
	}

	goodHandIn := DecideGate(GateInput{
		Scope: scope,
		Tool: ToolRequest{
			Kind: ToolHandIn, HandInTargetMatch: true,
		},
		Form:          securitySpec(),
		HandInContent: []byte(validSecurityJSON()),
	})
	if goodHandIn.Kind != PermissionAllow || goodHandIn.Result == nil ||
		goodHandIn.Result.Verdict != VerdictNothingMustChange {
		t.Fatalf("good hand-in = %+v, want allow with result", goodHandIn)
	}
}
