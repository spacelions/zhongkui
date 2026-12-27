// gate.go joins the permission check and the result-form check into one
// decision for a reviewer tool request. Every step must pass the permission
// rules first; when the step is handing in the finished result file, its
// contents must also pass form validation before the write is allowed.

package check

// GateInput holds the facts needed to decide one reviewer tool request.
type GateInput struct {
	Scope         PermissionScope
	Tool          ToolRequest
	Form          FormSpec
	HandInContent []byte
}

// GateDecision is the single final decision for one reviewer tool request.
type GateDecision struct {
	Kind      PermissionKind
	Reason    string
	TryScript string
	Result    *FormResult
}

// DecideGate checks permission for in.Tool against in.Scope and, for an
// allowed hand-in, validates in.HandInContent against in.Form.
func DecideGate(in GateInput) GateDecision {
	perm := Permission(in.Scope, in.Tool)
	if perm.Kind != PermissionAllow || in.Tool.Kind != ToolHandIn {
		return GateDecision{
			Kind:      perm.Kind,
			Reason:    perm.Reason,
			TryScript: perm.TryScript,
		}
	}
	res, err := ValidateForm(in.Form, in.HandInContent)
	if err != nil {
		return GateDecision{
			Kind:   PermissionDeny,
			Reason: "invalid result form: " + err.Error(),
		}
	}
	return GateDecision{
		Kind:   PermissionAllow,
		Result: &res,
	}
}
