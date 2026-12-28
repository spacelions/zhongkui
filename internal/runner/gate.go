// Package runner holds domain-agnostic AI step execution mechanics, starting
// with the per-step tool gate, shared by flows and cli's hidden gate command.
// Domain-specific execution lives in subpackages such as
// internal/runner/pullrequest.
//
// gate.go implements the hidden "zk dashboard gate" helper that an AI
// reviewer's hook calls on every tool request. It loads the run's fixed policy
// file from outside the checkout, looks up the configured vendor, reads one
// bounded request from standard input, checks any file paths on disk, asks the
// check rules for a decision, and writes the vendor's JSON reply to standard
// output without opening the database.
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/ai"
	"github.com/spacelions/zhongkui/internal/check"
	"github.com/spacelions/zhongkui/internal/check/form"
)

// GatePolicy is the fixed per-run permission and result-form policy written
// outside the checkout and passed to the hidden gate helper.
type GatePolicy struct {
	RunID        string    `json:"run_id"`
	Vendor       string    `json:"vendor"`
	CheckoutDir  string    `json:"checkout_dir"`
	MaterialDir  string    `json:"material_dir"`
	OutputDir    string    `json:"output_dir,omitempty"`
	ConvOutRoot  string    `json:"conversation_output_root,omitempty"`
	Conversation string    `json:"conversation_id,omitempty"`
	OwnedTasks   []string  `json:"owned_tasks,omitempty"`
	TryScript    string    `json:"try_script"`
	ResultFile   string    `json:"result_file"`
	Form         form.Spec `json:"form"`
}

// Gate evaluates one bounded AI PreToolUse request from stdin against the
// fixed run policy at policyPath and writes the vendor's JSON response to
// stdout. It uses no database connection and fails closed if policy loading or
// vendor lookup fails.
func Gate(
	ctx context.Context, vendors Vendors, policyPath string,
	stdin io.Reader, stdout io.Writer,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	policy, err := loadGatePolicy(policyPath)
	if err != nil {
		return err
	}
	vendor, err := vendors.Lookup(policy.Vendor)
	if err != nil {
		return err
	}
	raw, err := readBounded(stdin, ai.MaxHookBytes)
	if err != nil {
		return err
	}
	req, err := vendor.DecodeHookRequest(raw)
	if err != nil {
		return emitDecision(vendor, policy, req, check.ToolOther,
			check.PermissionDecision{
				Kind: check.PermissionDeny, Reason: err.Error(),
			}, stdout)
	}
	scope, tool := buildGateRequest(policy, req)
	decision := decideGate(scope, tool, policy.Form, []byte(req.Content))
	return emitDecision(vendor, policy, req, tool.Kind, decision, stdout)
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

func emitDecision(
	vendor ai.Vendor, policy GatePolicy, req ai.HookRequest,
	action check.ToolKind, decision check.PermissionDecision, stdout io.Writer,
) error {
	spec := ai.ResponseSpec{Kind: ai.ResponseDeny, Reason: decision.Reason}
	switch decision.Kind {
	case check.PermissionAllow:
		spec = ai.ResponseSpec{Kind: ai.ResponseAllow}
	case check.PermissionRewrite:
		spec = ai.ResponseSpec{
			Kind: ai.ResponseRewrite, TryScript: decision.TryScript,
		}
	case check.PermissionDeny:
	}
	resp, err := vendor.BuildHookResponse(req, spec)
	if err == nil {
		slog.Debug("gate decision",
			"run_id", policy.RunID, "vendor", policy.Vendor,
			"tool", req.ToolName, "action", action, "decision", decision.Kind)
		_, err = stdout.Write(append(resp, '\n'))
	}
	return err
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
		if !validPolicyPath(path) {
			return fmt.Errorf("gate policy %s must be an absolute path", name)
		}
	}
	if (p.OutputDir != "" && !validPolicyPath(p.OutputDir)) ||
		(p.ConvOutRoot != "" && !validPolicyPath(p.ConvOutRoot)) {
		return errors.New("gate policy output roots must be absolute paths")
	}
	return form.ValidateSpec(p.Form)
}

func validPolicyPath(path string) bool {
	return filepath.IsAbs(path) && !strings.ContainsAny(path, "\x00\r\n") &&
		filepath.Clean(path) != "/"
}

func buildGateRequest(
	policy GatePolicy, req ai.HookRequest,
) (check.PermissionScope, check.ToolRequest) {
	scope := check.PermissionScope{
		TryScript:      policy.TryScript,
		AllowCheckout:  true,
		AllowMaterial:  true,
		AllowOwnOutput: policy.OutputDir != "" || policy.ConvOutRoot != "",
		AllowHandIn:    true,
	}
	tool := check.ToolRequest{
		Kind:     check.ToolOther,
		ToolName: req.ToolName,
		ConversationMismatch: policy.Conversation != "" &&
			req.ConversationID != policy.Conversation,
	}
	switch req.Tool {
	case ai.HookToolRead:
		tool.Kind = check.ToolRead
		resolveReadTarget(policy, req, &tool)
	case ai.HookToolCommand:
		tool.Kind, tool.CommandLine = check.ToolCommand, req.CommandLine
		tool.BypassSandbox, tool.IsDaemon = req.BypassSandbox, req.IsDaemon
	case ai.HookToolTask:
		tool.Kind = check.ToolTask
		tool.TaskAction = check.TaskAction(req.TaskAction)
		tool.TaskID, tool.TaskOwned = req.TaskID, taskOwned(policy, req)
	case ai.HookToolWrite:
		tool.Kind = check.ToolHandIn
		tool.HandInAppend = req.Append
		tool.HandInArtifactMeta = req.HasArtifactMetadata
		tool.HandInTargetMatch, tool.HandInDeniedReason = resolveHandInTarget(
			policy.ResultFile, req.Path,
		)
	default:
	}
	return scope, tool
}

func taskOwned(policy GatePolicy, req ai.HookRequest) bool {
	if req.ConversationID == "" {
		return false
	}
	if req.TaskAction == string(check.TaskList) {
		return true
	}
	if policy.OwnedTasks != nil {
		return slices.Contains(policy.OwnedTasks, req.TaskID)
	}
	if prefix, rest, hasSlash := strings.Cut(req.TaskID, "/"); hasSlash {
		return prefix == req.ConversationID && validSegment(rest)
	}
	return validSegment(req.TaskID)
}

func readBounded(r io.Reader, limit int64) ([]byte, error) {
	if r == nil {
		return nil, nil
	}
	return io.ReadAll(io.LimitReader(r, limit+1))
}
