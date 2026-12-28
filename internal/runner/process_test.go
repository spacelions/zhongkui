package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/agy"
	"github.com/spacelions/zhongkui/internal/check/form"
)

func TestLaunchObserveSettleAndStopRun(t *testing.T) {
	dir := t.TempDir()
	outDir := filepath.Join(dir, "out")
	runDir := filepath.Join(dir, "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}

	prog := filepath.Join(dir, "fake-agy")
	formJSON := string(validReviewFormJSON())
	script := "#!/bin/sh\nprintf '%s' '" + formJSON + "' > '" +
		filepath.Join(runDir, "result.json") + "'\n" +
		`printf '{"conversation_id":"conv-9","status":"SUCCESS",` +
		`"response":"ok"}\n'` + "\n"
	if err := os.WriteFile(prog, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(runDir, "settings.json")
	schema := filepath.Join(runDir, "form.json")
	for _, p := range []string{settings, schema} {
		if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	spec := form.Spec{
		Form: form.Review, Version: form.Version, Reviewer: "Gemini", Round: 1,
	}
	pol := GatePolicy{
		RunID: "run-proc", CheckoutDir: runDir, MaterialDir: runDir,
		TryScript: prog, ResultFile: filepath.Join(runDir, "result.json"),
		Form: spec,
	}
	polBytes, err := json.Marshal(pol)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(runDir, "gate.json"), polBytes, 0o600,
	); err != nil {
		t.Fatal(err)
	}

	step := PreparedStep{
		vendor: vendorGemini,
		agyInv: agy.Invocation{
			Program: prog, Model: "gemini-4", Workspace: runDir,
			SettingsFile: settings, SchemaFile: schema, Prompt: "check",
			Home: dir,
		},
	}
	// Launch + Abort path.
	aborted, err := Launch(
		t.Context(), step, "run-abort", filepath.Join(dir, "out-abort"),
	)
	if err != nil {
		t.Fatalf("Launch(abort): %v", err)
	}
	if err := aborted.Abort(); err != nil {
		t.Fatalf("Abort: %v", err)
	}

	// Launch error propagates cleanly.
	badStep := step
	badStep.agyInv.Program = "/nonexistent/agy"
	if _, err := Launch(
		t.Context(), badStep, "run-bad", filepath.Join(dir, "out-bad"),
	); err == nil {
		t.Fatal("Launch with bad program succeeded")
	}

	// Normal Launch + Release + Observe + Settle + StopRun.
	pending, err := Launch(t.Context(), step, "run-proc", outDir)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if err := pending.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	<-pending.Done()

	obs, err := ReadObservation("run-proc", outDir, runDir, pending.Identity)
	if err != nil {
		t.Fatalf("ReadObservation: %v", err)
	}
	if obs.Alive || !obs.EndedPresent || !obs.EndedValid ||
		!obs.OutputPresent || !obs.OutputValid ||
		obs.ConversationID != "conv-9" || !obs.ResultPresent ||
		obs.FormSpec.Reviewer != "Gemini" || obs.FormError != "" {
		t.Fatalf("unexpected observation: %+v", obs)
	}
	dec := Settle(
		obs.EndedAt.Add(time.Second), obs.EndedAt.Add(RunTimeout),
		obs, false, "",
	)
	if dec.Outcome != EndPosting || dec.Form == nil {
		t.Fatalf("Settle = %+v", dec)
	}
	if res, err := StopRun(t.Context(), pending.Identity); err != nil ||
		!res.Stopped {
		t.Fatalf("StopRun(exited) = %+v, %v", res, err)
	}
	// Survivor mapping helper.
	mapped := fromAgyStopResult(agy.StopResult{
		Matched: true, Stopped: false,
		Survivors: []agy.ProcessIdentity{{PID: 77, SessionID: 77, StartTime: "s"}},
	})
	if !mapped.Matched || mapped.Stopped || len(mapped.Survivors) != 1 ||
		mapped.Survivors[0].PID != 77 {
		t.Fatalf("fromAgyStopResult = %+v", mapped)
	}
}

func TestReadObservationEdgeCasesAndMissingGatePolicy(t *testing.T) {
	// StructuredOutput fallback + missing gate.json sets FormError so exited
	// run fails visibly instead of reaching posting!
	outDir := t.TempDir()
	runDir := t.TempDir()
	rawOut := `{"conversation_id":"c2","status":"SUCCESS","structured_output":` +
		string(validReviewFormJSON()) + `}`
	if err := os.WriteFile(
		filepath.Join(outDir, agy.OutFile), []byte(rawOut), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	endedAt := time.Now().UTC().Round(0)
	rawEnd, err := json.Marshal(agy.EndedRecord{
		RunID: "run-nogate", ExitCode: 0, EndedAt: endedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(outDir, agy.EndedFile), rawEnd, 0o600,
	); err != nil {
		t.Fatal(err)
	}
	_, dec, err := ObserveAndSettle(t.Context(), ObserveInput{
		RunID: "run-nogate", OutputDir: outDir, RunDir: runDir,
		DeadlineAt: endedAt.Add(RunTimeout),
	})
	if err != nil || dec.Outcome != EndFailed ||
		!strings.Contains(dec.Reason, "run gate policy unreadable:") {
		t.Fatalf("missing gate.json settle = %+v, %v", dec, err)
	}

	// Empty runDir sets FormError; corrupt ended file sets EndedError.
	if err := os.WriteFile(
		filepath.Join(outDir, agy.EndedFile), []byte("{bad"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	obs, err := ReadObservation("run-x", outDir, "", ProcessIdentity{})
	if err != nil {
		t.Fatalf("ReadObservation(empty runDir): %v", err)
	}
	if !obs.EndedPresent || obs.EndedValid || obs.EndedError == "" ||
		!obs.OutputPresent || !obs.OutputValid || !obs.ResultPresent ||
		obs.FormError == "" {
		t.Fatalf("unexpected empty runDir obs: %+v", obs)
	}

	// readObservationWith propagates IsAlive errors.
	aliveErr := errors.New("proc scan failed")
	if _, err := readObservationWith(
		"run-x", outDir, runDir, ProcessIdentity{},
		func(ProcessIdentity) (bool, error) { return false, aliveErr },
	); !errors.Is(err, aliveErr) {
		t.Fatalf("readObservationWith IsAlive error = %v", err)
	}

	// Empty out.json, corrupt out.json, non-regular out.json, missing dir.
	emptyOut := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(emptyOut, agy.OutFile), []byte("   \n"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	var o1 Observation
	readOutputArtifact(emptyOut, &o1)
	if o1.OutputPresent {
		t.Errorf("blank out.json marked present: %+v", o1)
	}
	badOut := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(badOut, agy.OutFile), []byte("not-json"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	var o2 Observation
	readOutputArtifact(badOut, &o2)
	if !o2.OutputPresent || o2.OutputValid || o2.OutputError == "" {
		t.Errorf("corrupt out.json: %+v", o2)
	}
	symOut := t.TempDir()
	if err := os.Symlink(
		filepath.Join(t.TempDir(), "x"), filepath.Join(symOut, agy.OutFile),
	); err != nil {
		t.Fatal(err)
	}
	var o3 Observation
	readOutputArtifact(symOut, &o3)
	if !o3.OutputPresent || o3.OutputValid ||
		!strings.Contains(o3.OutputError, "regular file") {
		t.Errorf("symlink out.json: %+v", o3)
	}
	var o4 Observation
	readOutputArtifact(filepath.Join(t.TempDir(), "absent"), &o4)
	if o4.OutputPresent {
		t.Errorf("absent outDir marked present: %+v", o4)
	}
}

func TestObserveAndSettleAllPaths(t *testing.T) {
	now := time.Now().UTC().Round(0)
	spec := form.Spec{
		Form: form.Review, Version: form.Version, Reviewer: "Gemini", Round: 1,
	}
	in := ObserveInput{
		RunID: "run-o", OutputDir: t.TempDir(), RunDir: t.TempDir(),
		DeadlineAt: now.Add(RunTimeout),
	}
	if _, dec, err := ObserveAndSettle(t.Context(), in); err != nil ||
		dec.Outcome != EndFailed {
		t.Fatalf("ObserveAndSettle(empty) = %+v, %v", dec, err)
	}

	readErr := errors.New("read failed")
	if _, _, err := observeAndSettleWith(
		t.Context(), in,
		func(string, string, string, ProcessIdentity) (Observation, error) {
			return Observation{}, readErr
		},
		StopRun,
	); !errors.Is(err, readErr) {
		t.Fatalf("first read error = %v", err)
	}

	// Alive within deadline -> EndWatch without calling StopRun.
	stopCalls := 0
	_, dec, err := observeAndSettleWith(
		t.Context(), in,
		func(string, string, string, ProcessIdentity) (Observation, error) {
			return Observation{Alive: true, FormSpec: spec}, nil
		},
		func(context.Context, ProcessIdentity) (StopResult, error) {
			stopCalls++
			return StopResult{Stopped: true}, nil
		},
	)
	if err != nil || dec.Outcome != EndWatch || stopCalls != 0 {
		t.Fatalf("EndWatch = %+v, stopCalls=%d, err=%v", dec, stopCalls, err)
	}

	// StopRun returning survivors defers settlement.
	expired := in
	expired.DeadlineAt = now.Add(-time.Second)
	_, _, err = observeAndSettleWith(
		t.Context(), expired,
		func(string, string, string, ProcessIdentity) (Observation, error) {
			return Observation{Alive: true, FormSpec: spec}, nil
		},
		func(context.Context, ProcessIdentity) (StopResult, error) {
			return StopResult{
				Matched: true, Stopped: false,
				Survivors: []ProcessIdentity{{PID: 99}},
			}, nil
		},
	)
	if err == nil || !strings.Contains(err.Error(), "survived") {
		t.Fatalf("survivor err = %v", err)
	}

	// EndStop stops process then re-observes; error on 2nd read propagates.
	calls := 0
	_, _, err = observeAndSettleWith(
		t.Context(), expired,
		func(string, string, string, ProcessIdentity) (Observation, error) {
			calls++
			if calls == 1 {
				return Observation{Alive: true, FormSpec: spec}, nil
			}
			return Observation{}, readErr
		},
		func(context.Context, ProcessIdentity) (StopResult, error) {
			return StopResult{Stopped: true}, nil
		},
	)
	if !errors.Is(err, readErr) {
		t.Fatalf("second read error = %v", err)
	}

	// EndStop re-observes timely output written just before stop -> EndPosting.
	calls = 0
	obs, dec, err := observeAndSettleWith(
		t.Context(), expired,
		func(string, string, string, ProcessIdentity) (Observation, error) {
			calls++
			if calls == 1 {
				return Observation{Alive: true, FormSpec: spec}, nil
			}
			return Observation{
				Alive: true, FormSpec: spec,
				EndedPresent: true, EndedValid: true,
				ExitCode: 0, EndedAt: expired.DeadlineAt.Add(-time.Second),
				OutputPresent: true, OutputValid: true,
				ConversationID: "conv-late", VendorSuccess: true,
				ResultPresent: true, ResultBytes: validReviewFormJSON(),
			}, nil
		},
		func(context.Context, ProcessIdentity) (StopResult, error) {
			return StopResult{Stopped: true}, nil
		},
	)
	if err != nil || dec.Outcome != EndPosting ||
		obs.ConversationID != "conv-late" {
		t.Fatalf("EndStop re-observe = obs:%+v dec:%+v err:%v", obs, dec, err)
	}
}
