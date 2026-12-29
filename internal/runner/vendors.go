// vendors.go holds the registry of AI review tools available to runner. It
// dispatches executable lookup, control-file preparation, and the command to
// launch through the unified internal/ai root without importing or naming any
// concrete AI vendor, and hands session launch, liveness checks, and process
// stopping to internal/runner/process.

package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spacelions/zhongkui/internal/ai"
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/runner/process"
	"github.com/spacelions/zhongkui/internal/sandbox"
)

// ProcessIdentity identifies one live OS process uniquely across PID reuse.
type ProcessIdentity = process.Identity

// StopResult reports what StopRun observed and whether every owned process
// exited.
type StopResult = process.StopResult

// PendingSession is a started waiting wrapper whose Identity must be saved
// before Release lets the AI program run.
type PendingSession = process.PendingSession

// PreparedStep is a validated, vendor-opaque AI step ready for Launch.
type PreparedStep struct {
	vendor ai.Vendor
	inv    ai.Invocation
}

// ControlOptions configures sandbox, gate, hook and vendor invocation setup.
type ControlOptions struct {
	Home          string
	Program       string
	Vendor        string
	VendorProgram string
	RunID         string
	Model         string
	Prompt        string
	GitDir        string
	Paths         Paths
	FormSpec      form.Spec
	AgentsMD      []byte
}

// Vendors maps configured AI vendor names to their outside-world clients.
type Vendors struct {
	byName map[string]ai.Vendor
}

// NewVendors builds a Vendors registry keyed by each vendor's Name. Nil
// entries and vendors with a blank name are ignored.
func NewVendors(vs ...ai.Vendor) Vendors {
	byName := make(map[string]ai.Vendor, len(vs))
	for _, v := range vs {
		if v == nil {
			continue
		}
		name := strings.TrimSpace(v.Name())
		if name == "" {
			continue
		}
		byName[name] = v
	}
	return Vendors{byName: byName}
}

// Lookup returns the registered AI vendor for name, or an error when name is
// empty or unknown. The zero value of Vendors reports every lookup as unknown.
func (v Vendors) Lookup(name string) (ai.Vendor, error) {
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("ai vendor name is empty")
	}
	vendor, ok := v.byName[name]
	if !ok {
		return nil, fmt.Errorf("unknown ai vendor %q", name)
	}
	return vendor, nil
}

// Find resolves the installed executable path for the named AI vendor.
func (v Vendors) Find(name string) (string, error) {
	vendor, err := v.Lookup(name)
	if err != nil {
		return "", err
	}
	return vendor.FindProgram()
}

// PrepareControls prepares the confined sandbox runner, pins zk, validates and
// writes the result schema, gate policy, hook script and vendor config files,
// and returns the validated opaque PreparedStep.
func (v Vendors) PrepareControls(opts ControlOptions) (PreparedStep, error) {
	vendor, err := v.Lookup(opts.Vendor)
	if err != nil {
		return PreparedStep{}, err
	}
	sb, err := sandbox.Prepare(sandbox.Options{
		RunID: opts.RunID, RunDir: opts.Paths.RunDir,
		CheckoutDir: opts.Paths.CheckoutDir, GitDir: opts.GitDir,
		ScratchDir: opts.Paths.ScratchDir,
	})
	if err != nil {
		return PreparedStep{}, err
	}
	if err := copyExecutable(opts.Program, opts.Paths.RunDir); err != nil {
		return PreparedStep{}, err
	}
	schema, err := form.Schema(opts.FormSpec.Form, opts.FormSpec.Version)
	if err != nil {
		return PreparedStep{}, err
	}
	policy := GatePolicy{
		RunID:       opts.RunID,
		Vendor:      opts.Vendor,
		CheckoutDir: sb.CheckoutDir,
		MaterialDir: opts.Paths.MaterialDir,
		ConvOutRoot: vendor.ConversationOutputRoot(opts.Home),
		TryScript:   sb.TryPath,
		ResultFile:  opts.Paths.ResultPath,
		Form:        opts.FormSpec,
	}
	if err := validateGatePolicy(policy); err != nil {
		return PreparedStep{}, err
	}
	if err := writeControlFiles(
		vendor, opts.Paths, policy, schema, opts.AgentsMD,
	); err != nil {
		return PreparedStep{}, err
	}
	inv := ai.Invocation{
		Program:      opts.VendorProgram,
		Model:        opts.Model,
		Workspace:    opts.Paths.WorkspaceDir,
		SettingsFile: opts.Paths.SettingsPath,
		SchemaFile:   opts.Paths.FormPath,
		Prompt:       opts.Prompt,
		Home:         opts.Home,
		TmpDir:       opts.Paths.VendorTmpDir,
	}
	if err := vendor.ValidateInvocation(inv); err != nil {
		return PreparedStep{}, err
	}
	return PreparedStep{vendor: vendor, inv: inv}, nil
}

// Launch starts the waiting independent AI session for step.
func Launch(
	ctx context.Context, step PreparedStep, runID, outputDir string,
) (*PendingSession, error) {
	if step.vendor == nil {
		return nil, errors.New("prepared step has no ai vendor")
	}
	cmd, err := step.vendor.Command(step.inv)
	if err != nil {
		return nil, err
	}
	return process.StartSession(ctx, process.SessionSpec{
		RunID: runID, Program: cmd.Program, Args: cmd.Args,
		Dir: cmd.Dir, OutputDir: outputDir, Env: cmd.Env,
	})
}

// IsAlive reports whether id matches a live OS process.
func IsAlive(id ProcessIdentity) (bool, error) { return process.IsAlive(id) }

// StopRun terminates any remaining verified processes of id before settling a
// run.
func StopRun(ctx context.Context, id ProcessIdentity) (StopResult, error) {
	return process.Stop(ctx, id)
}
