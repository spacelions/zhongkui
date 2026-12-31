// Package runner holds domain-agnostic AI step execution mechanics, starting
// with the per-step tool gate, shared by flows and cli's hidden gate command.
// Domain-specific execution lives in subpackages such as
// internal/runner/pullrequest.
//
// gate.go implements the hidden "zk dashboard gate" helper that an AI
// reviewer's hook calls on every tool request. It loads the run's fixed policy
// file from outside the checkout, reads one bounded request from standard
// input, checks any file paths on disk, asks the check rules for a decision,
// and writes the vendor's reply to standard output through Responder
// without opening the database.
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spacelions/zhongkui/internal/ai"
	"github.com/spacelions/zhongkui/internal/check"
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/sharedkernel"
)

// GatePolicy is the fixed per-run permission and result-form policy written
// outside the checkout and passed to the hidden gate helper.
type GatePolicy struct {
	RunID       string    `json:"run_id"`
	Vendor      string    `json:"vendor"`
	CheckoutDir string    `json:"checkout_dir"`
	MaterialDir string    `json:"material_dir"`
	Home        string    `json:"home,omitempty"`
	TryScript   string    `json:"try_script"`
	ResultFile  string    `json:"result_file"`
	Form        form.Spec `json:"form"`
}

// Responder translates one incoming vendor tool request into ai.ToolUse,
// invokes decide, and encodes the resulting ai.Decision in the vendor's wire
// format.
type Responder interface {
	Reply(
		vendor, home string, raw []byte, decide func(ai.ToolUse) ai.Decision,
	) ([]byte, error)
}

// Gate evaluates AI reviewer tool requests against a fixed run policy using
// Responder.
type Gate struct {
	responder Responder
}

// NewGate returns a Gate backed by responder.
func NewGate(responder Responder) Gate {
	return Gate{responder: responder}
}

// gateCommand returns the hidden gate command handed to the AI adapter so
// adapters never hardcode zk's subcommand layout.
func gateCommand(zkPath, policyPath string) []string {
	return []string{zkPath, "dashboard", "gate", policyPath}
}

// Evaluate reads one bounded AI tool request from stdin, checks it against
// the fixed run policy at policyPath, and writes the vendor's reply to stdout.
// It uses no database connection and fails closed on policy, vendor, or read
// errors.
func (g Gate) Evaluate(
	ctx context.Context, policyPath string,
	stdin io.Reader, stdout io.Writer,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if g.responder == nil {
		return fmt.Errorf("%w: no AI responder configured", ai.ErrVendor)
	}
	policy, err := loadGatePolicy(policyPath)
	if err != nil {
		return err
	}
	raw, err := readBounded(stdin, ai.MaxHookBytes)
	if err != nil {
		return err
	}
	resp, err := g.responder.Reply(
		policy.Vendor, policy.Home, raw,
		func(use ai.ToolUse) ai.Decision {
			scope, tool := buildGateRequest(policy, use)
			perm := decideGate(scope, tool, policy.Form, []byte(use.Content))
			return toAIDecision(perm, use.Command)
		},
	)
	if err != nil {
		return err
	}
	_, err = stdout.Write(append(resp, '\n'))
	return err
}

func decideGate(
	scope check.PermissionScope, tool check.ToolRequest,
	spec form.Spec, handIn []byte,
) check.PermissionDecision {
	perm := check.Permission(scope, tool)
	if perm.Kind != check.PermissionAllow || tool.Kind != check.ToolHandIn {
		return perm
	}
	if _, err := form.Validate(spec, handIn); err != nil {
		return check.PermissionDecision{
			Kind:   check.PermissionDeny,
			Reason: "invalid result form: " + err.Error(),
		}
	}
	return perm
}

func toAIDecision(
	perm check.PermissionDecision, command string,
) ai.Decision {
	switch perm.Kind {
	case check.PermissionAllow:
		return ai.Decision{Kind: ai.DecisionAllow}
	case check.PermissionRewrite:
		return ai.Decision{
			Kind:    ai.DecisionRewrite,
			Command: confineCommand(perm.TryScript, command),
		}
	default:
		return ai.Decision{Kind: ai.DecisionDeny, Reason: perm.Reason}
	}
}

func confineCommand(tryScript, command string) string {
	return quotePOSIX(tryScript) + " -- " + quotePOSIX(command)
}

func quotePOSIX(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func loadGatePolicy(path string) (GatePolicy, error) {
	if strings.TrimSpace(path) == "" {
		return GatePolicy{}, errors.New("gate policy path is empty")
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return GatePolicy{}, fmt.Errorf("opening gate policy directory: %w", err)
	}
	data, err := readRegularFile(root, filepath.Base(path))
	err = errors.Join(err, root.Close())
	if err != nil {
		return GatePolicy{}, fmt.Errorf("reading gate policy: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var policy GatePolicy
	if err := dec.Decode(&policy); err != nil {
		return GatePolicy{}, fmt.Errorf("decoding gate policy: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return GatePolicy{}, errors.New("trailing data in gate policy")
	}
	return policy, validateGatePolicy(policy)
}

func readRegularFile(root *os.Root, name string) ([]byte, error) {
	fi, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("must be a regular file")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	data, err := readBounded(f, ai.MaxHookBytes)
	err = errors.Join(err, f.Close())
	if err == nil && len(data) > ai.MaxHookBytes {
		err = errors.New("file exceeds 1 MiB limit")
	}
	return data, err
}

func validateGatePolicy(p GatePolicy) error {
	if strings.TrimSpace(p.RunID) == "" {
		return errors.New("gate policy missing run_id")
	}
	if strings.TrimSpace(p.Vendor) == "" {
		return errors.New("gate policy missing vendor")
	}
	for name, path := range map[string]string{
		"checkout_dir": p.CheckoutDir, "material_dir": p.MaterialDir,
		"try_script": p.TryScript, "result_file": p.ResultFile,
	} {
		if _, err := sharedkernel.ParseAbsPath(path); err != nil {
			return fmt.Errorf("gate policy %s must be an absolute path", name)
		}
	}
	if p.Home != "" {
		if _, err := sharedkernel.ParseAbsPath(p.Home); err != nil {
			return errors.New("gate policy home must be an absolute path")
		}
	}
	return form.ValidateSpec(p.Form)
}

func buildGateRequest(
	policy GatePolicy, use ai.ToolUse,
) (check.PermissionScope, check.ToolRequest) {
	scope := check.PermissionScope{
		TryScript:      policy.TryScript,
		AllowOwnOutput: policy.Home != "",
	}
	tool := check.ToolRequest{
		Kind:     check.ToolOther,
		ToolName: use.Name,
	}
	switch use.Kind {
	case ai.ToolRead:
		tool.Kind = check.ToolRead
		resolveReadTarget(policy, use, &tool)
	case ai.ToolCommand:
		tool.Kind, tool.CommandLine = check.ToolCommand, use.Command
		tool.Unconfined, tool.Detached = use.Unconfined, use.Detached
	case ai.ToolTask:
		tool.Kind = check.ToolTask
		tool.TaskAction = translateTaskAction(use.Task)
		tool.TaskID, tool.TaskOwned = use.TaskID, use.OwnTask
	case ai.ToolWrite:
		tool.Kind = check.ToolHandIn
		tool.HandInAppend, tool.HandInExtras = use.Append, use.Extras
		tool.HandInTargetMatch, tool.HandInDeniedReason = resolveHandInTarget(
			policy.ResultFile, use.Path,
		)
	case ai.ToolUnreadable:
		tool.Kind, tool.UnreadableReason = check.ToolUnreadable, use.Problem
	default:
	}
	return scope, tool
}

func translateTaskAction(action ai.TaskAction) check.TaskAction {
	switch action {
	case ai.TaskList:
		return check.TaskList
	case ai.TaskInspect:
		return check.TaskInspect
	case ai.TaskStop:
		return check.TaskStop
	case ai.TaskAnswer:
		return check.TaskAnswer
	default:
		return check.TaskOther
	}
}

func readBounded(r io.Reader, limit int64) ([]byte, error) {
	if r == nil {
		return nil, nil
	}
	return io.ReadAll(io.LimitReader(r, limit+1))
}
