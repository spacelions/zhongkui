// Package gate decides whether one AI reviewer tool request stays within the
// fixed scope of a review run and validates the structured JSON result form
// handed in at the end of a review. It reads no files and imports only the Go
// standard library.
//
// gate.go joins the permission check and result-form check into one decision.
package gate

// Input holds the facts needed to decide one reviewer tool request.
type Input struct {
	Scope         PermissionScope
	Tool          ToolRequest
	Form          FormSpec
	HandInContent []byte
}

// Decision is the single final decision for one reviewer tool request.
type Decision struct {
	Kind      PermissionKind
	Reason    string
	TryScript string
	Result    *FormResult
}

// Decide checks permission for in.Tool against in.Scope and, for an allowed
// hand-in, validates in.HandInContent against in.Form.
func Decide(in Input) Decision {
	perm := Permission(in.Scope, in.Tool)
	if perm.Kind != PermissionAllow || in.Tool.Kind != ToolHandIn {
		return Decision{
			Kind:      perm.Kind,
			Reason:    perm.Reason,
			TryScript: perm.TryScript,
		}
	}
	res, err := ValidateForm(in.Form, in.HandInContent)
	if err != nil {
		return Decision{
			Kind:   PermissionDeny,
			Reason: "invalid result form: " + err.Error(),
		}
	}
	return Decision{
		Kind:   PermissionAllow,
		Result: &res,
	}
}
