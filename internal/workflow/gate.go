// gate.go joins the permission check and the result-form check into one
// decision for a reviewer tool request. Every step must pass the permission
// rules first; when the step is handing in the finished result file, its
// contents must also pass form validation before the write is allowed.

package workflow

import "github.com/spacelions/zhongkui/internal/check"

// GateInput holds the facts needed to decide one reviewer tool request.
type GateInput struct {
	Scope         check.PermissionScope
	Tool          check.ToolRequest
	Form          FormSpec
	HandInContent []byte
}

// GateDecision is the single final decision for one reviewer tool request.
type GateDecision struct {
	Kind      check.PermissionKind
	Reason    string
	TryScript string
	Result    *FormResult
}

// DecideGate checks permission for in.Tool against in.Scope and, for an
// allowed hand-in, validates in.HandInContent against in.Form.
func DecideGate(in GateInput) GateDecision {
	perm := check.Permission(in.Scope, in.Tool)
	if perm.Kind != check.PermissionAllow || in.Tool.Kind != check.ToolHandIn {
		return GateDecision{
			Kind:      perm.Kind,
			Reason:    perm.Reason,
			TryScript: perm.TryScript,
		}
	}
	res, err := ValidateForm(in.Form, in.HandInContent)
	if err != nil {
		return GateDecision{
			Kind:   check.PermissionDeny,
			Reason: "invalid result form: " + err.Error(),
		}
	}
	return GateDecision{
		Kind:   check.PermissionAllow,
		Result: &res,
	}
}
