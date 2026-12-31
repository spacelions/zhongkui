// Run observation and settlement orchestration: inspects a running AI step's
// process liveness, exit record, AI report, gate policy and handed-in result
// file through ReadReport and internal/runner/process, settles
// outcomes through ClassifyEnd, and stops verified sessions before settling a
// run while preserving late outputs.

package runner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/spacelions/zhongkui/internal/ai"
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/runner/process"
)

const maxRunResultBytes = form.MaxBytes + 1

// Observation holds vendor-agnostic liveness, exit and file facts for one run.
type Observation struct {
	EndedInput
	Session string
}

// ReadReport reads one finished AI run's output file and translates it into
// ai.Report.
type ReadReport func(vendor, outputDir, fileName string) (ai.Report, error)

// ReadObservation inspects process liveness, exit record, AI report, saved
// gate form spec, and handed-in result file for one run.
func ReadObservation(
	readReport ReadReport, vendor, runID, outputDir, runDir string,
	id ProcessIdentity,
) (Observation, error) {
	return readObservationWith(readReport, ObserveInput{
		Vendor: vendor, RunID: runID, OutputDir: outputDir,
		RunDir: runDir, Identity: id,
	}, IsAlive)
}

func readObservationWith(
	readReport ReadReport, in ObserveInput,
	isAlive func(ProcessIdentity) (bool, error),
) (Observation, error) {
	if readReport == nil {
		return Observation{}, fmt.Errorf("%w: no AI report function configured", ai.ErrVendor)
	}
	alive, err := isAlive(in.Identity)
	if err != nil {
		return Observation{}, err
	}
	var obs Observation
	obs.Alive = alive
	ended, ok, eErr := process.ReadEnded(in.OutputDir, in.RunID)
	obs.ExitCode, obs.EndedAt, obs.EndedPresent = ended.ExitCode, ended.EndedAt, ok
	if ok && eErr == nil {
		obs.EndedValid = true
	} else if eErr != nil {
		obs.EndedError = eErr.Error()
	}
	reportResult, err := readOutputArtifact(readReport, in.Vendor, in.OutputDir, &obs)
	if err != nil {
		return Observation{}, err
	}
	readRunFiles(in.Vendor, in.RunID, in.RunDir, &obs)
	checkResultConflict(&obs, reportResult)
	if !obs.ResultPresent && len(reportResult) > 0 {
		obs.ResultPresent, obs.ResultBytes = true, reportResult
	}
	return obs, nil
}

func readOutputArtifact(
	readReport ReadReport, vendor, outputDir string, obs *Observation,
) ([]byte, error) {
	rep, rErr := readReport(vendor, outputDir, process.OutFile)
	if errors.Is(rErr, ai.ErrVendor) {
		return nil, rErr
	}
	if errors.Is(rErr, fs.ErrNotExist) {
		return nil, nil
	}
	obs.OutputPresent = true
	if rErr == nil {
		obs.OutputValid = true
		obs.Session = rep.Session
		obs.AIDone = rep.Done
		obs.AIFailure = rep.Failure
		return rep.Result, nil
	}
	obs.OutputError = rErr.Error()
	return nil, nil
}

func readRunFiles(vendor, runID, runDir string, obs *Observation) {
	if runDir == "" {
		obs.FormError = "run gate policy unreadable: run directory is empty"
		return
	}
	pol, pErr := loadGatePolicy(filepath.Join(runDir, "gate.json"))
	switch {
	case pErr != nil:
		obs.FormError = "run gate policy unreadable: " + pErr.Error()
	case pol.RunID != runID:
		obs.FormError = fmt.Sprintf(
			"run gate policy unreadable: run_id %q does not match %q",
			pol.RunID, runID,
		)
	case pol.Vendor != vendor:
		obs.FormError = fmt.Sprintf(
			"run gate policy unreadable: vendor %q does not match %q",
			pol.Vendor, vendor,
		)
	default:
		obs.FormSpec = pol.Form
	}
	raw, hasRes, rErr := readRootFileOptional(
		runDir, "result.json", maxRunResultBytes,
	)
	if rErr != nil {
		obs.FormError = cmp.Or(
			obs.FormError, "reading result.json: "+rErr.Error(),
		)
	} else if hasRes {
		obs.ResultPresent, obs.ResultBytes = true, raw
	}
}

func checkResultConflict(obs *Observation, reportResult []byte) {
	if !obs.ResultPresent || len(reportResult) == 0 || obs.FormError != "" {
		return
	}
	resFile, err := form.Validate(obs.FormSpec, obs.ResultBytes)
	if err != nil {
		return
	}
	var otherVerdict string
	if resOut, err := form.Validate(obs.FormSpec, reportResult); err == nil {
		otherVerdict = resOut.Verdict
	} else if v, ok := form.ExtractVerdict(reportResult); ok {
		otherVerdict = v
	}
	if otherVerdict != "" && otherVerdict != resFile.Verdict {
		obs.FormError = fmt.Sprintf(
			"result.json verdict %q disagrees with structured output %q",
			resFile.Verdict, otherVerdict,
		)
	}
}

// Settle classifies an observed run through ClassifyEnd.
func Settle(
	now, deadlineAt time.Time, obs Observation,
	cancelled bool, cancelReason string,
) EndedDecision {
	in := obs.EndedInput
	in.Now, in.DeadlineAt = now, deadlineAt
	in.Cancelled, in.CancelReason = cancelled, cancelReason
	return ClassifyEnd(in)
}

// ObserveInput identifies one running step to observe, stop if needed, and
// classify.
type ObserveInput struct {
	Vendor                   string
	RunID, OutputDir, RunDir string
	Identity                 ProcessIdentity
	DeadlineAt               time.Time
	Cancelled                bool
	CancelReason             string
}

// ObserveAndSettle reads a running step's liveness and artifacts, stops any
// verified processes before settling the run, and re-observes on stop so late
// outputs are preserved.
func ObserveAndSettle(
	ctx context.Context, readReport ReadReport, in ObserveInput,
) (Observation, EndedDecision, error) {
	return observeAndSettleWith(ctx, readReport, in, func(
		r ReadReport, oi ObserveInput,
	) (Observation, error) {
		return ReadObservation(
			r, oi.Vendor, oi.RunID, oi.OutputDir, oi.RunDir, oi.Identity,
		)
	}, StopRun)
}

func observeAndSettleWith(
	ctx context.Context, readReport ReadReport, in ObserveInput,
	readObs func(ReadReport, ObserveInput) (Observation, error),
	stopFn func(context.Context, ProcessIdentity) (StopResult, error),
) (Observation, EndedDecision, error) {
	obs, err := readObs(readReport, in)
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
			cmp.Or(stopErr, errors.New("run process survived stop"))
	}
	if dec.Outcome == EndStop {
		obs, err = readObs(readReport, in)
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
