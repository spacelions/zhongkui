package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/agy"
	"github.com/spacelions/zhongkui/internal/check"
	"github.com/spacelions/zhongkui/internal/workflow"
)

const (
	maxGateBytes  = 1 << 20
	maxAuditChars = 512
)

// GatePolicy is the fixed per-run permission and result-form policy written
// outside the checkout and passed to the hidden gate helper.
type GatePolicy struct {
	RunID        string            `json:"run_id"`
	CheckoutDir  string            `json:"checkout_dir"`
	MaterialDir  string            `json:"material_dir"`
	OutputDir    string            `json:"output_dir,omitempty"`
	ConvOutRoot  string            `json:"conversation_output_root,omitempty"`
	Conversation string            `json:"conversation_id,omitempty"`
	OwnedTasks   []string          `json:"owned_tasks,omitempty"`
	TryScript    string            `json:"try_script"`
	ResultFile   string            `json:"result_file"`
	AuditLog     string            `json:"audit_log"`
	Form         workflow.FormSpec `json:"form"`
}

type gateAuditEntry struct {
	Time     string `json:"time"`
	RunID    string `json:"run_id"`
	Tool     string `json:"tool"`
	Action   string `json:"action,omitempty"`
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}

// Gate evaluates one bounded agy PreToolUse request from stdin against the
// fixed run policy at policyPath, appends a private audit record to
// steps.jsonl, and writes the verified JSON response to stdout. It uses no
// database connection and fails closed if policy loading or audit logging
// fails.
func (Flow) Gate(
	ctx context.Context, policyPath string, stdin io.Reader, stdout io.Writer,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	policy, err := loadGatePolicy(policyPath)
	if err != nil {
		return err
	}
	raw, err := readBounded(stdin, maxGateBytes)
	if err != nil {
		return err
	}
	if len(raw) > maxGateBytes {
		return emitDecision(policy, "invalid", check.ToolOther,
			workflow.GateDecision{
				Kind:   check.PermissionDeny,
				Reason: "tool request exceeds 1 MiB limit",
			}, agy.HookRequest{}, stdout)
	}
	req, err := agy.DecodeRequest(raw)
	if err != nil {
		tool := req.ToolName
		if tool == "" {
			tool = "invalid"
		}
		return emitDecision(policy, tool, check.ToolOther,
			workflow.GateDecision{
				Kind: check.PermissionDeny, Reason: err.Error(),
			}, req, stdout)
	}
	in := buildGateInput(policy, req)
	return emitDecision(policy, req.ToolName, in.Tool.Kind,
		workflow.DecideGate(in), req, stdout)
}

func emitDecision(
	policy GatePolicy, tool string, action check.ToolKind,
	decision workflow.GateDecision, req agy.HookRequest, stdout io.Writer,
) error {
	spec := agy.ResponseSpec{Kind: agy.ResponseDeny, Reason: decision.Reason}
	switch decision.Kind {
	case check.PermissionAllow:
		spec = agy.ResponseSpec{Kind: agy.ResponseAllow}
	case check.PermissionRewrite:
		spec = agy.ResponseSpec{
			Kind: agy.ResponseRewrite, TryScript: decision.TryScript,
		}
	case check.PermissionDeny:
	}
	resp, err := agy.BuildResponse(req, spec)
	if err == nil {
		entry := gateAuditEntry{
			Time:     time.Now().UTC().Format(time.RFC3339Nano),
			RunID:    policy.RunID,
			Tool:     cleanAudit(tool),
			Action:   string(action),
			Decision: string(decision.Kind),
			Reason:   cleanAudit(decision.Reason),
		}
		err = appendGateAudit(policy.AuditLog, entry)
	}
	if err == nil {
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
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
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
	data, err := readBounded(f, maxGateBytes)
	err = errors.Join(err, f.Close())
	if err == nil && len(data) > maxGateBytes {
		err = errors.New("file exceeds 1 MiB limit")
	}
	return data, err
}

func validateGatePolicy(p GatePolicy) error {
	if strings.TrimSpace(p.RunID) == "" {
		return errors.New("gate policy missing run_id")
	}
	for name, path := range map[string]string{
		"checkout_dir": p.CheckoutDir, "material_dir": p.MaterialDir,
		"try_script": p.TryScript, "result_file": p.ResultFile,
		"audit_log": p.AuditLog,
	} {
		if !validPolicyPath(path) {
			return fmt.Errorf("gate policy %s must be an absolute path", name)
		}
	}
	if (p.OutputDir != "" && !validPolicyPath(p.OutputDir)) ||
		(p.ConvOutRoot != "" && !validPolicyPath(p.ConvOutRoot)) {
		return errors.New("gate policy output roots must be absolute paths")
	}
	return workflow.ValidateFormSpec(p.Form)
}

func validPolicyPath(path string) bool {
	return filepath.IsAbs(path) && !strings.ContainsAny(path, "\x00\r\n") &&
		filepath.Clean(path) != "/"
}

func buildGateInput(policy GatePolicy, req agy.HookRequest) workflow.GateInput {
	scope := check.PermissionScope{
		TryScript:      policy.TryScript,
		AllowCheckout:  true,
		AllowMaterial:  true,
		AllowOwnOutput: policy.OutputDir != "" || policy.ConvOutRoot != "",
		AllowHandIn:    true,
	}
	tool := check.ToolRequest{
		ToolName: req.ToolName,
		ConversationMismatch: policy.Conversation != "" &&
			req.ConversationID != policy.Conversation,
	}
	in := workflow.GateInput{Scope: scope, Form: policy.Form}
	switch req.ToolName {
	case agy.ToolReadFile:
		tool.Kind = check.ToolRead
		resolveReadTarget(policy, req, &tool)
	case agy.ToolRunCommand:
		tool.Kind, tool.CommandLine = check.ToolCommand, req.CommandLine
		tool.BypassSandbox, tool.IsDaemon = req.BypassSandbox, req.IsDaemon
	case agy.ToolManageTask:
		tool.Kind = check.ToolTask
		tool.TaskAction = check.TaskAction(req.TaskAction)
		tool.TaskID, tool.TaskOwned = req.TaskID, taskOwned(policy, req)
	case agy.ToolWriteFile:
		tool.Kind = check.ToolHandIn
		tool.HandInAppend = req.Append
		tool.HandInArtifactMeta = req.HasArtifactMetadata
		tool.HandInTargetMatch, tool.HandInDeniedReason = resolveHandInTarget(
			policy.ResultFile, req.Path,
		)
		in.HandInContent = []byte(req.Content)
	}
	in.Tool = tool
	return in
}

func taskOwned(policy GatePolicy, req agy.HookRequest) bool {
	if req.ConversationID == "" {
		return false
	}
	if req.TaskAction == string(check.TaskList) {
		return true
	}
	if policy.OwnedTasks != nil {
		return slices.Contains(policy.OwnedTasks, req.TaskID)
	}
	return validSegment(req.TaskID)
}

func appendGateAudit(path string, entry gateAuditEntry) error {
	line, err := json.Marshal(entry)
	if err == nil {
		err = writeAuditAt(path, append(line, '\n'))
	}
	return err
}

func writeAuditAt(path string, line []byte) error {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("opening audit directory: %w", err)
	}
	err = writeAuditLine(root, filepath.Base(path), line)
	return errors.Join(err, root.Close())
}

func writeAuditLine(root *os.Root, name string, line []byte) error {
	fi, err := root.Lstat(name)
	if err == nil && !fi.Mode().IsRegular() {
		return errors.New("audit log must be a regular file")
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := root.OpenFile(
		name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600,
	)
	if err != nil {
		return err
	}
	_, err = f.Write(line)
	return errors.Join(err, f.Close())
}

func readBounded(r io.Reader, limit int64) ([]byte, error) {
	if r == nil {
		return nil, nil
	}
	return io.ReadAll(io.LimitReader(r, limit+1))
}
