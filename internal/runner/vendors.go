// vendors.go holds the registry of AI review tools available to runner. It
// dispatches step preparation through the unified internal/ai root without
// importing or naming any concrete AI vendor, and hands session launch,
// liveness checks, and process stopping to internal/runner/process.

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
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
	program ai.Program
}

// ControlOptions configures sandbox, gate, and AI program setup for one step.
type ControlOptions struct {
	Home     string
	Program  string
	Vendor   string
	RunID    string
	Model    string
	Prompt   string
	GitDir   string
	Paths    Paths
	FormSpec form.Spec
	AgentsMD []byte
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
		return nil, fmt.Errorf("%w: vendor name is empty", ai.ErrVendor)
	}
	vendor, ok := v.byName[name]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ai.ErrVendor, name)
	}
	return vendor, nil
}

// PrepareControls prepares the confined sandbox runner, pins zk, builds the
// gate policy, asks the AI vendor what to run, writes the policy and vendor
// pre-run files into RunDir, and returns the validated opaque PreparedStep.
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
		Home:        opts.Home,
		TryScript:   sb.TryPath,
		ResultFile:  opts.Paths.ResultPath,
		Form:        opts.FormSpec,
	}
	if err := validateGatePolicy(policy); err != nil {
		return PreparedStep{}, err
	}
	gateBytes, gateErr := json.MarshalIndent(policy, "", "  ")
	prog, progErr := vendor.Program(ai.Assignment{
		Vendor:       opts.Vendor,
		Model:        opts.Model,
		Instructions: opts.Prompt,
		RunDir:       opts.Paths.RunDir,
		WorkDir:      opts.Paths.WorkspaceDir,
		Home:         opts.Home,
		TmpDir:       opts.Paths.VendorTmpDir,
		Gate:         gateCommand(opts.Paths.ZKPath, opts.Paths.GatePath),
		Form:         schema,
	})
	if err := errors.Join(gateErr, progErr); err != nil {
		return PreparedStep{}, err
	}
	files := make([]ai.File, 0, len(prog.Files)+2)
	files = append(files, ai.File{Path: "gate.json", Data: gateBytes})
	if len(opts.AgentsMD) > 0 {
		files = append(files, ai.File{
			Path: filepath.Join("workspace", "AGENTS.md"), Data: opts.AgentsMD,
		})
	}
	files = append(files, prog.Files...)
	if err := writeRunFiles(opts.Paths.RunDir, files); err != nil {
		return PreparedStep{}, err
	}
	return PreparedStep{program: prog}, nil
}

// Launch starts the waiting independent AI session for step.
func Launch(
	ctx context.Context, step PreparedStep, runID, outputDir string,
) (*PendingSession, error) {
	if strings.TrimSpace(step.program.Path) == "" {
		return nil, errors.New("prepared step has no ai program")
	}
	return process.StartSession(ctx, process.SessionSpec{
		RunID: runID, Program: step.program.Path, Args: step.program.Args,
		Dir: step.program.Dir, OutputDir: outputDir, Env: step.program.Env,
	})
}

// IsAlive reports whether id matches a live OS process.
func IsAlive(id ProcessIdentity) (bool, error) { return process.IsAlive(id) }

// StopRun terminates any remaining verified processes of id before settling a
// run.
func StopRun(ctx context.Context, id ProcessIdentity) (StopResult, error) {
	return process.Stop(ctx, id)
}
