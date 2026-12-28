// Generic AI step process management: prepares sandbox, gate, hook and schema
// controls, launches an isolated reviewer session, observes its liveness and
// artifacts, settles its outcome through ClassifyEnd, and stops verified
// current-boot sessions.

package runner

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/spacelions/zhongkui/internal/agy"
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/sandbox"
)

const (
	maxOutFileBytes   = (2 << 20) + 1
	maxRunResultBytes = form.MaxBytes + 1
)

// ControlOptions configures sandbox, gate, hook and invocation preparation.
type ControlOptions struct {
	Home     string
	Program  string
	AgyBin   string
	RunID    string
	Model    string
	Prompt   string
	GitDir   string
	Paths    Paths
	FormSpec form.Spec
	AgentsMD []byte
}

// Observation holds the process liveness and private files read for one run.
type Observation struct {
	Alive         bool
	Ended         agy.EndedRecord
	EndedPresent  bool
	EndedValid    bool
	EndedError    string
	Output        agy.Output
	OutputPresent bool
	OutputValid   bool
	OutputError   string
	FormSpec      form.Spec
	ResultPresent bool
	ResultBytes   []byte
}

// PrepareControls prepares the confined sandbox runner, pins zk, writes the
// result schema, gate policy, hook script and agy config files, and returns
// the validated agy invocation.
func PrepareControls(opts ControlOptions) (agy.Invocation, error) {
	sb, err := sandbox.Prepare(sandbox.Options{
		RunID: opts.RunID, RunDir: opts.Paths.RunDir,
		CheckoutDir: opts.Paths.CheckoutDir, GitDir: opts.GitDir,
		ScratchDir: opts.Paths.ScratchDir,
	})
	if err != nil {
		return agy.Invocation{}, err
	}
	if err := copyExecutable(opts.Program, opts.Paths.RunDir); err != nil {
		return agy.Invocation{}, err
	}
	schema, err := form.Schema(opts.FormSpec.Form, opts.FormSpec.Version)
	if err != nil {
		return agy.Invocation{}, err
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
		return agy.Invocation{}, err
	}
	inv := agy.Invocation{
		Program:      opts.AgyBin,
		Model:        opts.Model,
		Workspace:    opts.Paths.WorkspaceDir,
		SettingsFile: opts.Paths.SettingsPath,
		SchemaFile:   opts.Paths.FormPath,
		Prompt:       opts.Prompt,
		Home:         opts.Home,
		TmpDir:       opts.Paths.AgyTmpDir,
	}
	return inv, inv.Validate()
}

// Launch validates inv and starts the waiting independent reviewer session.
func Launch(
	ctx context.Context, inv agy.Invocation, runID, outputDir string,
) (*agy.PendingSession, error) {
	return agy.Start(ctx, inv, runID, outputDir)
}

// ReadObservation inspects the process liveness, exit record, vendor output
// envelope, saved gate form spec, and handed-in result file for one run.
func ReadObservation(
	runID, outputDir, runDir string, id agy.ProcessIdentity, fallback form.Spec,
) (Observation, error) {
	return readObservationWith(
		runID, outputDir, runDir, id, fallback, agy.IsAlive,
	)
}

func readObservationWith(
	runID, outputDir, runDir string, id agy.ProcessIdentity, fallback form.Spec,
	isAlive func(agy.ProcessIdentity) (bool, error),
) (Observation, error) {
	alive, err := isAlive(id)
	if err != nil {
		return Observation{}, err
	}
	obs := Observation{Alive: alive, FormSpec: fallback}
	ended, ok, eErr := agy.ReadEnded(outputDir, runID)
	obs.Ended, obs.EndedPresent = ended, ok
	if ok && eErr == nil {
		obs.EndedValid = true
	} else if eErr != nil {
		obs.EndedError = eErr.Error()
	}
	readOutputArtifact(outputDir, &obs)
	if runDir != "" {
		gatePath := filepath.Join(runDir, "gate.json")
		if pol, pErr := loadGatePolicy(gatePath); pErr == nil {
			obs.FormSpec = pol.Form
		}
		if raw, hasRes, rErr := readRootFileOptional(
			runDir, "result.json", maxRunResultBytes,
		); hasRes && rErr == nil {
			obs.ResultPresent, obs.ResultBytes = true, raw
		}
	}
	if !obs.ResultPresent && len(obs.Output.StructuredOutput) > 0 {
		obs.ResultPresent = true
		obs.ResultBytes = obs.Output.StructuredOutput
	}
	return obs, nil
}

// Settle classifies an observed run through ClassifyEnd.
func Settle(
	now, deadlineAt time.Time, obs Observation,
	cancelled bool, cancelReason string,
) EndedDecision {
	return ClassifyEnd(EndedInput{
		Now:             now,
		DeadlineAt:      deadlineAt,
		Alive:           obs.Alive,
		Cancelled:       cancelled,
		CancelReason:    cancelReason,
		EndedPresent:    obs.EndedPresent,
		EndedValid:      obs.EndedValid,
		EndedError:      obs.EndedError,
		ExitCode:        obs.Ended.ExitCode,
		EndedAt:         obs.Ended.EndedAt,
		OutputPresent:   obs.OutputPresent,
		OutputValid:     obs.OutputValid,
		OutputError:     obs.OutputError,
		VendorSucceeded: obs.Output.Succeeded(),
		VendorStatus:    obs.Output.Status,
		VendorError:     obs.Output.Error,
		FormSpec:        obs.FormSpec,
		ResultPresent:   obs.ResultPresent,
		ResultBytes:     obs.ResultBytes,
	})
}

// ObserveInput identifies one running step to observe, stop if needed, and
// classify.
type ObserveInput struct {
	RunID, OutputDir, RunDir string
	Identity                 agy.ProcessIdentity
	DeadlineAt               time.Time
	FallbackForm             form.Spec
	Cancelled                bool
	CancelReason             string
}

// ObserveAndSettle reads a running step's liveness and artifacts, stops any
// verified current-boot processes before freeing the slot, and re-observes on
// stop so late outputs are preserved.
func ObserveAndSettle(
	ctx context.Context, in ObserveInput,
) (Observation, EndedDecision, error) {
	return observeAndSettleWith(ctx, in, ReadObservation, StopRun)
}

func observeAndSettleWith(
	ctx context.Context, in ObserveInput,
	readObs func(
		string, string, string, agy.ProcessIdentity, form.Spec,
	) (Observation, error),
	stopFn func(context.Context, agy.ProcessIdentity) (agy.StopResult, error),
) (Observation, EndedDecision, error) {
	obs, err := readObs(
		in.RunID, in.OutputDir, in.RunDir, in.Identity, in.FallbackForm,
	)
	if err != nil {
		return Observation{}, EndedDecision{}, err
	}
	now := time.Now().UTC().Round(0)
	dec := Settle(now, in.DeadlineAt, obs, in.Cancelled, in.CancelReason)
	if dec.Outcome == EndWatch {
		return obs, dec, nil
	}
	res, stopErr := stopFn(ctx, in.Identity)
	if stopErr != nil || !res.Stopped || len(res.Survivors) > 0 {
		return Observation{}, EndedDecision{},
			cmp.Or(stopErr, errors.New("review process survived stop"))
	}
	if dec.Outcome == EndStop {
		obs, err = readObs(
			in.RunID, in.OutputDir, in.RunDir, in.Identity, in.FallbackForm,
		)
		if err != nil {
			return Observation{}, EndedDecision{}, err
		}
		obs.Alive = false
		dec = Settle(
			time.Now().UTC().Round(0), in.DeadlineAt, obs,
			in.Cancelled, in.CancelReason,
		)
	}
	return obs, dec, nil
}

// StopRun terminates any remaining verified processes of id before a run slot
// is freed. Runs whose recorded start time predates the machine's current boot
// are never passed to agy.Stop.
func StopRun(
	ctx context.Context, id agy.ProcessIdentity,
) (agy.StopResult, error) {
	return stopRunWith(ctx, id, agy.SameBoot, agy.Stop)
}

func stopRunWith(
	ctx context.Context, id agy.ProcessIdentity,
	checkBoot func(string) (bool, error),
	stop func(context.Context, agy.ProcessIdentity) (agy.StopResult, error),
) (agy.StopResult, error) {
	if id.PID <= 1 || id.SessionID <= 1 || id.StartTime == "" {
		return agy.StopResult{Stopped: true}, nil
	}
	same, err := checkBoot(id.StartTime)
	if err != nil {
		return agy.StopResult{}, err
	}
	if !same {
		return agy.StopResult{Stopped: true}, nil
	}
	return stop(ctx, id)
}

func readOutputArtifact(outputDir string, obs *Observation) {
	rawOut, hasOut, oErr := readRootFileOptional(
		outputDir, agy.OutFile, maxOutFileBytes,
	)
	if !hasOut {
		return
	}
	if oErr != nil {
		obs.OutputPresent, obs.OutputError = true, oErr.Error()
		return
	}
	if len(bytes.TrimSpace(rawOut)) == 0 {
		return
	}
	obs.OutputPresent = true
	out, dErr := agy.DecodeOutput(rawOut)
	if dErr != nil {
		obs.OutputError = dErr.Error()
		return
	}
	obs.Output, obs.OutputValid = out, true
}
