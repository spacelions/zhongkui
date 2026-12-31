// step.go prepares and starts one generic AI step through PrepareProgram and
// internal/runner/process, without naming any AI vendor or vendor-specific
// file layout.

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

// PrepareProgram prepares the program, arguments, explicit environment, and
// pre-run files for one AI step without writing to disk or starting any
// process.
type PrepareProgram func(a ai.Assignment) (ai.Program, error)

// PrepareControls validates the prepare function, form, and assignment through
// PrepareProgram, prepares the confined sandbox runner, pins zk, builds the
// gate policy, writes the policy and pre-run files into RunDir, and returns
// the validated opaque PreparedStep.
func PrepareControls(
	prepare PrepareProgram, opts ControlOptions,
) (PreparedStep, error) {
	if prepare == nil {
		return PreparedStep{}, fmt.Errorf("%w: no AI prepare function configured", ai.ErrVendor)
	}
	schema, schemaErr := form.Schema(opts.FormSpec.Form, opts.FormSpec.Version)
	prog, progErr := prepare(ai.Assignment{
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
	if err := errors.Join(
		schemaErr, progErr, checkVendorFiles(prog.Files),
	); err != nil {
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
	policyErr := validateGatePolicy(policy)
	gateBytes, gateErr := json.MarshalIndent(policy, "", "  ")
	if err := errors.Join(policyErr, gateErr); err != nil {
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

func checkVendorFiles(files []ai.File) error {
	reserved := map[string]struct{}{
		"zk":                                    {},
		"gate.json":                             {},
		"result.json":                           {},
		"try.sb":                                {},
		"try.sh":                                {},
		filepath.Join("workspace", "AGENTS.md"): {},
	}
	reservedDirs := map[string]struct{}{
		"checkout": {},
		"material": {},
		"tmp":      {},
	}
	for _, f := range files {
		clean, ok := cleanRunRelPath(f.Path)
		if !ok {
			return fmt.Errorf("invalid AI file path %q", f.Path)
		}
		first, _, _ := strings.Cut(clean, string(filepath.Separator))
		_, fileClash := reserved[clean]
		_, dirClash := reservedDirs[first]
		if fileClash || dirClash {
			return fmt.Errorf("AI file %q collides with runner-owned path", clean)
		}
	}
	return nil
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
