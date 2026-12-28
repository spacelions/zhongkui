// Run observation and settlement orchestration: inspects a running AI step's
// process liveness, exit record, vendor output envelope, gate policy and
// handed-in result file, settles outcomes through ClassifyEnd, and stops
// verified sessions before freeing slots while preserving late outputs.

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
)

const (
	maxOutFileBytes   = (2 << 20) + 1
	maxRunResultBytes = form.MaxBytes + 1
)

// Observation holds the vendor-agnostic process liveness and private files
// read for one run.
type Observation struct {
	Alive          bool
	ExitCode       int
	EndedAt        time.Time
	EndedPresent   bool
	EndedValid     bool
	EndedError     string
	ConversationID string
	OutputPresent  bool
	OutputValid    bool
	OutputError    string
	VendorSuccess  bool
	VendorStatus   string
	VendorError    string
	FormSpec       form.Spec
	FormError      string
	ResultPresent  bool
	ResultBytes    []byte
}

// ReadObservation inspects the process liveness, exit record, vendor output
// envelope, saved gate form spec, and handed-in result file for one run.
func ReadObservation(
	runID, outputDir, runDir string, id ProcessIdentity,
) (Observation, error) {
	return readObservationWith(runID, outputDir, runDir, id, func(
		pid ProcessIdentity,
	) (bool, error) {
		return agy.IsAlive(toAgyID(pid))
	})
}

func readObservationWith(
	runID, outputDir, runDir string, id ProcessIdentity,
	isAlive func(ProcessIdentity) (bool, error),
) (Observation, error) {
	alive, err := isAlive(id)
	if err != nil {
		return Observation{}, err
	}
	obs := Observation{Alive: alive}
	ended, ok, eErr := agy.ReadEnded(outputDir, runID)
	obs.ExitCode, obs.EndedAt, obs.EndedPresent = ended.ExitCode, ended.EndedAt, ok
	if ok && eErr == nil {
		obs.EndedValid = true
	} else if eErr != nil {
		obs.EndedError = eErr.Error()
	}
	structured := readOutputArtifact(outputDir, &obs)
	if runDir == "" {
		obs.FormError = "run directory is empty"
	} else {
		gatePath := filepath.Join(runDir, "gate.json")
		if pol, pErr := loadGatePolicy(gatePath); pErr == nil {
			obs.FormSpec = pol.Form
		} else {
			obs.FormError = pErr.Error()
		}
		if raw, hasRes, rErr := readRootFileOptional(
			runDir, "result.json", maxRunResultBytes,
		); hasRes && rErr == nil {
			obs.ResultPresent, obs.ResultBytes = true, raw
		}
	}
	if !obs.ResultPresent && len(structured) > 0 {
		obs.ResultPresent, obs.ResultBytes = true, structured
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
		ExitCode:        obs.ExitCode,
		EndedAt:         obs.EndedAt,
		OutputPresent:   obs.OutputPresent,
		OutputValid:     obs.OutputValid,
		OutputError:     obs.OutputError,
		VendorSucceeded: obs.VendorSuccess,
		VendorStatus:    obs.VendorStatus,
		VendorError:     obs.VendorError,
		FormSpec:        obs.FormSpec,
		FormError:       obs.FormError,
		ResultPresent:   obs.ResultPresent,
		ResultBytes:     obs.ResultBytes,
	})
}

// ObserveInput identifies one running step to observe, stop if needed, and
// classify.
type ObserveInput struct {
	RunID, OutputDir, RunDir string
	Identity                 ProcessIdentity
	DeadlineAt               time.Time
	Cancelled                bool
	CancelReason             string
}

// ObserveAndSettle reads a running step's liveness and artifacts, stops any
// verified processes before freeing the slot, and re-observes on stop so late
// outputs are preserved.
func ObserveAndSettle(
	ctx context.Context, in ObserveInput,
) (Observation, EndedDecision, error) {
	return observeAndSettleWith(ctx, in, ReadObservation, StopRun)
}

func observeAndSettleWith(
	ctx context.Context, in ObserveInput,
	readObs func(string, string, string, ProcessIdentity) (Observation, error),
	stopFn func(context.Context, ProcessIdentity) (StopResult, error),
) (Observation, EndedDecision, error) {
	obs, err := readObs(in.RunID, in.OutputDir, in.RunDir, in.Identity)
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
		obs, err = readObs(in.RunID, in.OutputDir, in.RunDir, in.Identity)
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

func readOutputArtifact(outputDir string, obs *Observation) []byte {
	rawOut, hasOut, oErr := readRootFileOptional(
		outputDir, agy.OutFile, maxOutFileBytes,
	)
	if !hasOut {
		return nil
	}
	if oErr != nil {
		obs.OutputPresent, obs.OutputError = true, oErr.Error()
		return nil
	}
	if len(bytes.TrimSpace(rawOut)) == 0 {
		return nil
	}
	obs.OutputPresent = true
	out, dErr := agy.DecodeOutput(rawOut)
	if dErr != nil {
		obs.OutputError = dErr.Error()
		return nil
	}
	obs.OutputValid = true
	obs.ConversationID = out.ConversationID
	obs.VendorSuccess = out.Succeeded()
	obs.VendorStatus, obs.VendorError = out.Status, out.Error
	return out.StructuredOutput
}
