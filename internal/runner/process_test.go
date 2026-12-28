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

	inv := agy.Invocation{
		Program: prog, Model: "gemini-4", Workspace: runDir,
		SettingsFile: settings, SchemaFile: schema, Prompt: "check",
		Home: dir,
	}
	pending, err := Launch(t.Context(), inv, "run-proc", outDir)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if err := pending.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	<-pending.Done()

	obs, err := ReadObservation(
		"run-proc", outDir, runDir, pending.Identity, form.Spec{},
	)
	if err != nil {
		t.Fatalf("ReadObservation: %v", err)
	}
	if obs.Alive || !obs.EndedPresent || !obs.EndedValid ||
		!obs.OutputPresent || !obs.OutputValid ||
		obs.Output.ConversationID != "conv-9" || !obs.ResultPresent ||
		obs.FormSpec.Reviewer != "Gemini" {
		t.Fatalf("unexpected observation: %+v", obs)
	}
	dec := Settle(
		obs.Ended.EndedAt.Add(time.Second), obs.Ended.EndedAt.Add(RunTimeout),
		obs, false, "",
	)
	if dec.Outcome != EndPosting || dec.Form == nil {
		t.Fatalf("Settle = %+v", dec)
	}

	// StopRun on the already-exited current-boot session succeeds cleanly.
	if res, err := StopRun(t.Context(), pending.Identity); err != nil ||
		!res.Stopped {
		t.Fatalf("StopRun(exited) = %+v, %v", res, err)
	}
}

func TestReadObservationEdgeCasesAndStopRunGuards(t *testing.T) {
	// StructuredOutput fallback when result.json is absent.
	outDir := t.TempDir()
	runDir := t.TempDir()
	rawOut := `{"conversation_id":"c2","status":"SUCCESS","structured_output":` +
		string(validReviewFormJSON()) + `}`
	if err := os.WriteFile(
		filepath.Join(outDir, agy.OutFile), []byte(rawOut), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(outDir, agy.EndedFile), []byte("{bad"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	fallback := form.Spec{
		Form: form.Review, Version: form.Version, Reviewer: "Gemini", Round: 1,
	}
	obs, err := ReadObservation(
		"run-x", outDir, runDir, agy.ProcessIdentity{}, fallback,
	)
	if err != nil {
		t.Fatalf("ReadObservation(structured fallback): %v", err)
	}
	if !obs.EndedPresent || obs.EndedValid || obs.EndedError == "" ||
		!obs.OutputPresent || !obs.OutputValid || !obs.ResultPresent ||
		obs.FormSpec.Reviewer != "Gemini" {
		t.Fatalf("unexpected fallback obs: %+v", obs)
	}

	// readObservationWith propagates IsAlive errors.
	aliveErr := errors.New("proc scan failed")
	if _, err := readObservationWith(
		"run-x", outDir, runDir, agy.ProcessIdentity{}, fallback,
		func(agy.ProcessIdentity) (bool, error) { return false, aliveErr },
	); !errors.Is(err, aliveErr) {
		t.Fatalf("readObservationWith IsAlive error = %v", err)
	}

	// Empty out.json, corrupt out.json, and non-regular out.json.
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
	// Missing output dir leaves OutputPresent false.
	var o4 Observation
	readOutputArtifact(filepath.Join(t.TempDir(), "absent"), &o4)
	if o4.OutputPresent {
		t.Errorf("absent outDir marked present: %+v", o4)
	}

	// StopRun guards: invalid identity, pre-boot never calls stop, boot error
	// propagates, and same-boot always invokes stop and returns survivors.
	if res, err := StopRun(t.Context(), agy.ProcessIdentity{}); err != nil ||
		!res.Stopped {
		t.Fatalf("empty StopRun = %+v, %v", res, err)
	}
	id := agy.ProcessIdentity{PID: 4242, SessionID: 4242, StartTime: "old"}
	stopCalled := false
	res, err := stopRunWith(
		t.Context(), id,
		func(string) (bool, error) { return false, nil },
		func(context.Context, agy.ProcessIdentity) (agy.StopResult, error) {
			stopCalled = true
			return agy.StopResult{}, nil
		},
	)
	if err != nil || stopCalled || !res.Stopped {
		t.Fatalf("pre-boot stopRunWith: called=%v res=%+v err=%v",
			stopCalled, res, err)
	}
	bootErr := errors.New("boot unavailable")
	res, err = stopRunWith(
		t.Context(), id,
		func(string) (bool, error) { return false, bootErr },
		func(context.Context, agy.ProcessIdentity) (agy.StopResult, error) {
			stopCalled = true
			return agy.StopResult{}, nil
		},
	)
	if !errors.Is(err, bootErr) || stopCalled || res.Stopped {
		t.Fatalf("boot error stopRunWith: called=%v res=%+v err=%v",
			stopCalled, res, err)
	}
	res, err = stopRunWith(
		t.Context(), id,
		func(string) (bool, error) { return true, nil },
		func(context.Context, agy.ProcessIdentity) (agy.StopResult, error) {
			stopCalled = true
			return agy.StopResult{
				Matched: true, Stopped: false,
				Survivors: []agy.ProcessIdentity{{PID: 4243}},
			}, nil
		},
	)
	if err != nil || !stopCalled || res.Stopped || len(res.Survivors) != 1 {
		t.Fatalf("same-boot survivor stopRunWith: called=%v res=%+v err=%v",
			stopCalled, res, err)
	}
}

func TestObserveAndSettleAllPaths(t *testing.T) {
	now := time.Now().UTC().Round(0)
	spec := form.Spec{
		Form: form.Review, Version: form.Version, Reviewer: "Gemini", Round: 1,
	}
	in := ObserveInput{
		RunID: "run-o", OutputDir: t.TempDir(), RunDir: t.TempDir(),
		DeadlineAt: now.Add(RunTimeout), FallbackForm: spec,
	}
	// Real ObserveAndSettle on an empty dead run settles to EndFailed.
	if _, dec, err := ObserveAndSettle(t.Context(), in); err != nil ||
		dec.Outcome != EndFailed {
		t.Fatalf("ObserveAndSettle(empty) = %+v, %v", dec, err)
	}

	readErr := errors.New("read failed")
	if _, _, err := observeAndSettleWith(
		t.Context(), in,
		func(
			string, string, string, agy.ProcessIdentity, form.Spec,
		) (Observation, error) {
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
		func(
			string, string, string, agy.ProcessIdentity, form.Spec,
		) (Observation, error) {
			return Observation{Alive: true, FormSpec: spec}, nil
		},
		func(context.Context, agy.ProcessIdentity) (agy.StopResult, error) {
			stopCalls++
			return agy.StopResult{Stopped: true}, nil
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
		func(
			string, string, string, agy.ProcessIdentity, form.Spec,
		) (Observation, error) {
			return Observation{Alive: true, FormSpec: spec}, nil
		},
		func(context.Context, agy.ProcessIdentity) (agy.StopResult, error) {
			return agy.StopResult{
				Matched: true, Stopped: false,
				Survivors: []agy.ProcessIdentity{{PID: 99}},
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
		func(
			string, string, string, agy.ProcessIdentity, form.Spec,
		) (Observation, error) {
			calls++
			if calls == 1 {
				return Observation{Alive: true, FormSpec: spec}, nil
			}
			return Observation{}, readErr
		},
		func(context.Context, agy.ProcessIdentity) (agy.StopResult, error) {
			return agy.StopResult{Stopped: true}, nil
		},
	)
	if !errors.Is(err, readErr) {
		t.Fatalf("second read error = %v", err)
	}

	// EndStop re-observes timely output written just before stop -> EndPosting.
	calls = 0
	obs, dec, err := observeAndSettleWith(
		t.Context(), expired,
		func(
			string, string, string, agy.ProcessIdentity, form.Spec,
		) (Observation, error) {
			calls++
			if calls == 1 {
				return Observation{Alive: true, FormSpec: spec}, nil
			}
			return Observation{
				Alive: true, FormSpec: spec,
				EndedPresent: true, EndedValid: true,
				Ended: agy.EndedRecord{
					ExitCode: 0, EndedAt: expired.DeadlineAt.Add(-time.Second),
				},
				OutputPresent: true, OutputValid: true,
				Output: agy.Output{
					ConversationID: "conv-late", Status: "SUCCESS",
				},
				ResultPresent: true, ResultBytes: validReviewFormJSON(),
			}, nil
		},
		func(context.Context, agy.ProcessIdentity) (agy.StopResult, error) {
			return agy.StopResult{Stopped: true}, nil
		},
	)
	if err != nil || dec.Outcome != EndPosting ||
		obs.Output.ConversationID != "conv-late" {
		t.Fatalf("EndStop re-observe = obs:%+v dec:%+v err:%v", obs, dec, err)
	}
}
