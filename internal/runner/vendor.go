// Vendor isolation for running AI steps: resolves supported AI executables,
// prepares sandbox and control files into an opaque PreparedStep, launches and
// stops isolated sessions behind vendor-agnostic ProcessIdentity, StopResult
// and PendingSession types.

package runner

import (
	"context"
	"fmt"

	"github.com/spacelions/zhongkui/internal/agy"
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/sandbox"
)

const vendorGemini = "gemini"

// ProcessIdentity identifies one live OS process uniquely across PID reuse.
type ProcessIdentity struct {
	PID, SessionID int
	StartTime      string
}

// StopResult reports what StopRun observed and whether every owned process
// exited.
type StopResult struct {
	Matched, Stopped bool
	Survivors        []ProcessIdentity
}

// PreparedStep is a validated, vendor-opaque AI step ready for Launch.
type PreparedStep struct {
	vendor string
	agyInv agy.Invocation
}

// PendingSession is a started waiting wrapper whose Identity must be persisted
// before Release is called.
type PendingSession struct {
	Identity ProcessIdentity
	agy      *agy.PendingSession
}

// Release lets the waiting wrapper execute the AI program.
func (p *PendingSession) Release() error { return p.agy.Release() }

// Abort terminates the waiting wrapper without launching the AI program.
func (p *PendingSession) Abort() error { return p.agy.Abort() }

// Done returns a channel closed once the wrapper exits and is reaped.
func (p *PendingSession) Done() <-chan struct{} { return p.agy.Done() }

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

// FindVendor resolves the installed executable path for vendor.
func FindVendor(vendor string) (string, error) {
	if vendor != vendorGemini {
		return "", fmt.Errorf("unsupported AI vendor %q", vendor)
	}
	return agy.FindProgram()
}

// PrepareControls prepares the confined sandbox runner, pins zk, writes the
// result schema, gate policy, hook script and vendor config files, and returns
// the validated opaque PreparedStep.
func PrepareControls(opts ControlOptions) (PreparedStep, error) {
	if opts.Vendor != vendorGemini {
		return PreparedStep{}, fmt.Errorf("unsupported AI vendor %q", opts.Vendor)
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
		CheckoutDir: sb.CheckoutDir,
		MaterialDir: opts.Paths.MaterialDir,
		ConvOutRoot: agy.BrainDir(opts.Home),
		TryScript:   sb.TryPath,
		ResultFile:  opts.Paths.ResultPath,
		Form:        opts.FormSpec,
	}
	if err := writeControlFiles(
		opts.Paths, policy, schema, opts.AgentsMD,
	); err != nil {
		return PreparedStep{}, err
	}
	inv := agy.Invocation{
		Program:      opts.VendorProgram,
		Model:        opts.Model,
		Workspace:    opts.Paths.WorkspaceDir,
		SettingsFile: opts.Paths.SettingsPath,
		SchemaFile:   opts.Paths.FormPath,
		Prompt:       opts.Prompt,
		Home:         opts.Home,
		TmpDir:       opts.Paths.VendorTmpDir,
	}
	return PreparedStep{vendor: opts.Vendor, agyInv: inv}, inv.Validate()
}

// Launch starts the waiting independent AI session for step.
func Launch(
	ctx context.Context, step PreparedStep, runID, outputDir string,
) (*PendingSession, error) {
	if step.vendor != vendorGemini {
		return nil, fmt.Errorf("unsupported AI vendor %q", step.vendor)
	}
	pending, err := agy.Start(ctx, step.agyInv, runID, outputDir)
	if err != nil {
		return nil, err
	}
	return &PendingSession{
		Identity: fromAgyID(pending.Identity), agy: pending,
	}, nil
}

// StopRun terminates any remaining verified processes of id before a run slot
// is freed.
func StopRun(ctx context.Context, id ProcessIdentity) (StopResult, error) {
	res, err := agy.Stop(ctx, toAgyID(id))
	return fromAgyStopResult(res), err
}

func toAgyID(id ProcessIdentity) agy.ProcessIdentity {
	return agy.ProcessIdentity{
		PID: id.PID, SessionID: id.SessionID, StartTime: id.StartTime,
	}
}

func fromAgyID(id agy.ProcessIdentity) ProcessIdentity {
	return ProcessIdentity{
		PID: id.PID, SessionID: id.SessionID, StartTime: id.StartTime,
	}
}

func fromAgyStopResult(r agy.StopResult) StopResult {
	out := StopResult{Matched: r.Matched, Stopped: r.Stopped}
	for _, s := range r.Survivors {
		out.Survivors = append(out.Survivors, fromAgyID(s))
	}
	return out
}
