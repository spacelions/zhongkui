package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/ai"
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/runner/process"
)

func TestLaunchObserveSettleAndStopRun(t *testing.T) {
	dir := t.TempDir()
	outDir := filepath.Join(dir, "out")
	runDir := filepath.Join(dir, "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}

	prog := filepath.Join(dir, "fake-ai")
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
		RunID: "run-proc", Vendor: "alpha", CheckoutDir: runDir,
		MaterialDir: runDir, TryScript: prog,
		ResultFile: filepath.Join(runDir, "result.json"), Form: spec,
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

	fv := fakeVendor{name: "alpha", program: prog}
	vendors := NewVendors(fv)
	step := PreparedStep{
		vendor: fv,
		inv: ai.Invocation{
			Program: prog, Model: "model-1", Workspace: runDir,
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
	badStep.inv.Program = "relative/prog"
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

	obs, err := ReadObservation(
		vendors, "alpha", "run-proc", outDir, runDir, pending.Identity,
	)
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
}

// commandVendor returns a fixed command or error, so that a test decides what
// Launch gets to start.
type commandVendor struct {
	fakeVendor
	cmd ai.Command
	err error
}

func (v commandVendor) Command(ai.Invocation) (ai.Command, error) {
	return v.cmd, v.err
}

// TestLaunchIsolatesEnvAndCapturesStreams checks that Launch starts exactly
// the vendor's command: nothing runs before Release, the program gets the
// vendor's arguments, working directory and environment and ZERO host secrets,
// stdout and stderr are captured separately in private files, the ended record
// is written, and a vendor that gives no command launches nothing.
func TestLaunchIsolatesEnvAndCapturesStreams(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "ghp_super_secret_token")
	t.Setenv("GH_TOKEN", "gho_super_secret_token")
	t.Setenv("LINEAR_API_KEY", "lin_api_super_secret_key")
	t.Setenv("GIT_DIR", "/must/not/leak/git")
	t.Setenv("GIT_WORK_TREE", "/must/not/leak/tree")
	t.Setenv("UNRELATED_HOST_VAR", "must_not_leak")

	captureDir, workDir, home := t.TempDir(), t.TempDir(), t.TempDir()
	prog := filepath.Join(t.TempDir(), "fake-ai")
	script := `#!/bin/sh
pwd > "` + captureDir + `/pwd.txt"
env > "` + captureDir + `/env.txt"
: > "` + captureDir + `/args.txt"
for a in "$@"; do printf '%s\n' "$a" >> "` + captureDir + `/args.txt"; done
printf 'diagnostic on stderr\n' >&2
printf '{"conversation_id":"conv-123","status":"SUCCESS",'
printf '"response":"ok","structured_output":{"form":"zk review","version":1}}\n'
`
	if err := os.WriteFile(prog, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	vendor := commandVendor{
		name: "alpha",
		cmd: ai.Command{
			Program: prog,
			Args:    []string{"--model", "model-1", "--print", "it's $HOME; *", ""},
			Dir:     workDir,
			Env: []string{
				"HOME=" + home, "PATH=/opt/extra/bin:/usr/bin:/bin",
				"TMPDIR=" + captureDir,
			},
		},
	}
	outputDir := filepath.Join(t.TempDir(), "logs", "run-42")
	pending, err := Launch(
		t.Context(), PreparedStep{vendor: vendor}, "run-42", outputDir,
	)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if pending.Identity.PID <= 1 ||
		pending.Identity.SessionID != pending.Identity.PID ||
		pending.Identity.StartTime == "" {
		t.Fatalf("unexpected identity: %+v", pending.Identity)
	}

	// Before Release: the wrapper is alive, there is no ended record, and the
	// program did not run yet.
	if alive, err := IsAlive(pending.Identity); err != nil || !alive {
		t.Fatalf("before release IsAlive: alive=%v err=%v", alive, err)
	}
	if _, ok, err := process.ReadEnded(outputDir, "run-42"); err != nil || ok {
		t.Fatalf("ended before release: ok=%v err=%v", ok, err)
	}
	if _, err := os.Stat(filepath.Join(captureDir, "env.txt")); !os.IsNotExist(
		err,
	) {
		t.Fatalf("program ran before Release: %v", err)
	}

	beforeRelease := time.Now().UTC().Add(-2 * time.Second)
	if err := pending.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	select {
	case <-pending.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("wrapper did not finish after Release")
	}
	if err := pending.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}

	ended, ok, err := process.ReadEnded(outputDir, "run-42")
	if err != nil || !ok {
		t.Fatalf("ReadEnded: ok=%v err=%v", ok, err)
	}
	if ended.RunID != "run-42" || ended.ExitCode != 0 ||
		ended.EndedAt.Before(beforeRelease) {
		t.Errorf("unexpected ended record: %+v", ended)
	}

	// The vendor finds its output where the session wrote it, and stderr is in
	// a file of its own.
	out, err := vendor.ReadOutput(outputDir)
	if err != nil {
		t.Fatalf("ReadOutput: %v", err)
	}
	if !out.Succeeded() || out.ConversationID != "conv-123" ||
		string(out.StructuredOutput) != `{"form":"zk review","version":1}` {
		t.Errorf("unexpected output: %+v", out)
	}
	stderrData, err := os.ReadFile(filepath.Join(outputDir, process.ErrFile))
	if err != nil ||
		strings.TrimSpace(string(stderrData)) != "diagnostic on stderr" {
		t.Errorf("stderr file: %q err=%v", stderrData, err)
	}
	for _, name := range []string{
		process.OutFile, process.ErrFile, process.EndedFile,
	} {
		info, err := os.Stat(filepath.Join(outputDir, name))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode: %v err=%v", name, info, err)
		}
	}

	// Working directory, exact arguments, and isolated environment.
	captured := map[string]string{}
	for _, name := range []string{"pwd.txt", "args.txt", "env.txt"} {
		data, err := os.ReadFile(filepath.Join(captureDir, name))
		if err != nil {
			t.Fatal(err)
		}
		captured[name] = strings.TrimSuffix(string(data), "\n")
	}
	wantDir, _ := filepath.EvalSymlinks(workDir)
	if gotDir, _ := filepath.EvalSymlinks(captured["pwd.txt"]); gotDir != wantDir {
		t.Errorf("pwd = %q, want %q", gotDir, wantDir)
	}
	gotArgs := strings.Split(captured["args.txt"], "\n")
	if !slices.Equal(gotArgs, vendor.cmd.Args) {
		t.Errorf("args:\ngot  %q\nwant %q", gotArgs, vendor.cmd.Args)
	}
	envText := captured["env.txt"]
	for _, forbidden := range []string{
		"GITHUB_TOKEN", "GH_TOKEN", "LINEAR_API_KEY", "UNRELATED_HOST_VAR",
		"GIT_DIR", "GIT_WORK_TREE", "ghp_super_secret_token",
		"gho_super_secret_token", "lin_api_super_secret_key", "must_not_leak",
	} {
		if strings.Contains(envText, forbidden) {
			t.Errorf("secret/host var %q leaked into child env:\n%s",
				forbidden, envText)
		}
	}
	for _, required := range vendor.cmd.Env {
		if !slices.Contains(strings.Split(envText, "\n"), required) {
			t.Errorf("missing %q in child env:\n%s", required, envText)
		}
	}

	// A vendor that gives no command launches nothing and leaves no files.
	vendor.err = errors.New("no command")
	badDir := filepath.Join(t.TempDir(), "run-bad")
	if _, err := Launch(
		t.Context(), PreparedStep{vendor: vendor}, "run-bad", badDir,
	); !errors.Is(err, vendor.err) {
		t.Errorf("Launch with failing Command = %v, want %v", err, vendor.err)
	}
	if _, err := os.Stat(badDir); !os.IsNotExist(err) {
		t.Errorf("failed Command still started a session: %v", err)
	}
}

func TestReadObservationEdgeCasesAndMissingGatePolicy(t *testing.T) {
	fv := fakeVendor{name: "alpha"}
	vendors := NewVendors(fv)

	// Unknown vendor returns an error immediately.
	if _, err := ReadObservation(
		vendors, "unknown", "run-1", t.TempDir(), t.TempDir(),
		ProcessIdentity{},
	); err == nil {
		t.Fatal("ReadObservation(unknown vendor) succeeded")
	}

	// StructuredOutput fallback + missing gate.json sets FormError so exited
	// run fails visibly instead of reaching posting.
	outDir := t.TempDir()
	runDir := t.TempDir()
	rawOut := `{"conversation_id":"c2","status":"SUCCESS","structured_output":` +
		string(validReviewFormJSON()) + `}`
	if err := os.WriteFile(
		filepath.Join(outDir, ai.OutFile), []byte(rawOut), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	endedAt := time.Now().UTC().Round(0)
	rawEnd, err := json.Marshal(process.EndedRecord{
		RunID: "run-nogate", ExitCode: 0, EndedAt: endedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(outDir, process.EndedFile), rawEnd, 0o600,
	); err != nil {
		t.Fatal(err)
	}
	_, dec, err := ObserveAndSettle(t.Context(), vendors, ObserveInput{
		Vendor: "alpha", RunID: "run-nogate", OutputDir: outDir, RunDir: runDir,
		DeadlineAt: endedAt.Add(RunTimeout),
	})
	if err != nil || dec.Outcome != EndFailed ||
		!strings.Contains(dec.Reason, "run gate policy unreadable:") {
		t.Fatalf("missing gate.json settle = %+v, %v", dec, err)
	}

	// Mismatched gate.json run_id fails visibly via FormError.
	mismatchPol := GatePolicy{
		RunID: "other-run", Vendor: "alpha", CheckoutDir: runDir,
		MaterialDir: runDir, TryScript: filepath.Join(runDir, "try.sh"),
		ResultFile: filepath.Join(runDir, "result.json"),
		Form: form.Spec{
			Form: form.Review, Version: form.Version, Reviewer: "Gemini", Round: 1,
		},
	}
	polBytes, err := json.Marshal(mismatchPol)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(runDir, "gate.json"), polBytes, 0o600,
	); err != nil {
		t.Fatal(err)
	}
	mismatchObs, err := ReadObservation(
		vendors, "alpha", "run-nogate", outDir, runDir, ProcessIdentity{},
	)
	if err != nil || !strings.Contains(mismatchObs.FormError, "does not match") {
		t.Fatalf("mismatched run_id obs = %+v, err=%v", mismatchObs, err)
	}

	// Mismatched gate.json vendor fails visibly via FormError.
	mismatchPol.RunID = "run-nogate"
	mismatchPol.Vendor = "beta"
	polBytes, err = json.Marshal(mismatchPol)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(runDir, "gate.json"), polBytes, 0o600,
	); err != nil {
		t.Fatal(err)
	}
	vendorMismatchObs, err := ReadObservation(
		vendors, "alpha", "run-nogate", outDir, runDir, ProcessIdentity{},
	)
	if err != nil || !strings.Contains(vendorMismatchObs.FormError, "vendor") {
		t.Fatalf("mismatched vendor obs = %+v, err=%v", vendorMismatchObs, err)
	}

	// Valid gate.json + unreadable symlink result.json sets FormError instead
	// of silently falling back to structured_output.
	mismatchPol.Vendor = "alpha"
	polBytes, err = json.Marshal(mismatchPol)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(runDir, "gate.json"), polBytes, 0o600,
	); err != nil {
		t.Fatal(err)
	}
	resPath := filepath.Join(runDir, "result.json")
	if err := os.Symlink(filepath.Join(t.TempDir(), "x"), resPath); err != nil {
		t.Fatal(err)
	}
	symObs, err := ReadObservation(
		vendors, "alpha", "run-nogate", outDir, runDir, ProcessIdentity{},
	)
	if err != nil || !strings.Contains(symObs.FormError, "reading result.json:") {
		t.Fatalf("symlink result.json obs = %+v, err=%v", symObs, err)
	}
	if dec := Settle(endedAt, endedAt.Add(RunTimeout), symObs, false, ""); dec.
		Outcome != EndFailed ||
		!strings.Contains(dec.Reason, "reading result.json:") ||
		strings.Contains(dec.Reason, "gate policy") {
		t.Fatalf("symlink result.json settled as %+v", dec)
	}
	// Unreadable symlink result.json with NO structured_output still fails
	// with the result.json read error rather than "no result form".
	noStructOut := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(noStructOut, ai.OutFile),
		[]byte(`{"conversation_id":"c4","status":"SUCCESS"}`), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(noStructOut, process.EndedFile), rawEnd, 0o600,
	); err != nil {
		t.Fatal(err)
	}
	symNoStructObs, err := ReadObservation(
		vendors, "alpha", "run-nogate", noStructOut, runDir, ProcessIdentity{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if dec := Settle(
		endedAt, endedAt.Add(RunTimeout), symNoStructObs, false, "",
	); dec.Outcome != EndFailed ||
		!strings.Contains(dec.Reason, "reading result.json:") {
		t.Fatalf("symlink result.json without structured settled as %+v", dec)
	}
	_ = os.Remove(resPath)

	// Conflicting verdicts between result.json and structured_output (both
	// full valid forms, or valid result.json + partial structured JSON) fail
	// visibly; agreeing verdicts succeed cleanly; invalid result.json passes
	// through without conflict error.
	changesForm := `{"form":"zk review","version":1,` +
		`"verdict":"changes needed",` +
		`"must_change":[{"number":1,"title":"Fix bug"}],` +
		`"earlier":[],"criteria":[],` +
		`"security_review":{"needed":"no","why":"safe"},` +
		`"text":"**Round 1 review (Gemini)**\n**Changes needed**\nFix bug"}`
	if err := os.WriteFile(resPath, []byte(changesForm), 0o600); err != nil {
		t.Fatal(err)
	}
	conflictObs, err := ReadObservation(
		vendors, "alpha", "run-nogate", outDir, runDir, ProcessIdentity{},
	)
	if err != nil || !strings.Contains(conflictObs.FormError, "disagrees") {
		t.Fatalf("conflicting full forms obs = %+v, err=%v", conflictObs, err)
	}
	if dec := Settle(
		endedAt, endedAt.Add(RunTimeout), conflictObs, false, "",
	); dec.Outcome != EndFailed {
		t.Fatalf("conflicting forms settled as %+v", dec)
	}
	if err := os.WriteFile(resPath, validReviewFormJSON(), 0o600); err != nil {
		t.Fatal(err)
	}
	agreeObs, err := ReadObservation(
		vendors, "alpha", "run-nogate", outDir, runDir, ProcessIdentity{},
	)
	if err != nil || agreeObs.FormError != "" {
		t.Fatalf("agreeing forms obs = %+v, err=%v", agreeObs, err)
	}
	partialOutDir := t.TempDir()
	partialOut := `{"conversation_id":"c3","status":"SUCCESS",` +
		`"structured_output":{"verdict":"changes needed"}}`
	if err := os.WriteFile(
		filepath.Join(partialOutDir, ai.OutFile), []byte(partialOut), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	partialObs, err := ReadObservation(
		vendors, "alpha", "run-nogate", partialOutDir, runDir, ProcessIdentity{},
	)
	if err != nil || !strings.Contains(partialObs.FormError, "disagrees") {
		t.Fatalf("partial structured conflict obs = %+v, err=%v", partialObs, err)
	}
	if err := os.WriteFile(resPath, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	invalidResObs, err := ReadObservation(
		vendors, "alpha", "run-nogate", outDir, runDir, ProcessIdentity{},
	)
	if err != nil || invalidResObs.FormError != "" {
		t.Fatalf("invalid result.json obs = %+v, err=%v", invalidResObs, err)
	}
	_ = os.Remove(resPath)

	// Empty runDir sets FormError; corrupt ended file sets EndedError.
	if err := os.WriteFile(
		filepath.Join(outDir, process.EndedFile), []byte("{bad"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	obs, err := ReadObservation(
		vendors, "alpha", "run-x", outDir, "", ProcessIdentity{},
	)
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
		vendors, ObserveInput{
			Vendor: "alpha", RunID: "run-x", OutputDir: outDir, RunDir: runDir,
		},
		func(ProcessIdentity) (bool, error) { return false, aliveErr },
	); !errors.Is(err, aliveErr) {
		t.Fatalf("readObservationWith IsAlive error = %v", err)
	}

	// Corrupt out.json sets OutputError; missing outputDir leaves absent.
	badOut := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(badOut, ai.OutFile), []byte("not-json"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	var o1 Observation
	readOutputArtifact(fv, badOut, &o1)
	if !o1.OutputPresent || o1.OutputValid || o1.OutputError == "" {
		t.Errorf("corrupt out.json: %+v", o1)
	}
	var o2 Observation
	readOutputArtifact(fv, filepath.Join(t.TempDir(), "absent"), &o2)
	if o2.OutputPresent {
		t.Errorf("absent outDir marked present: %+v", o2)
	}
}

func TestObserveAndSettleAllPaths(t *testing.T) {
	now := time.Now().UTC().Round(0)
	vendors := NewVendors(fakeVendor{name: "alpha"})
	spec := form.Spec{
		Form: form.Review, Version: form.Version, Reviewer: "Gemini", Round: 1,
	}
	in := ObserveInput{
		Vendor: "alpha", RunID: "run-o", OutputDir: t.TempDir(),
		RunDir: t.TempDir(), DeadlineAt: now.Add(RunTimeout),
	}
	if _, dec, err := ObserveAndSettle(t.Context(), vendors, in); err != nil ||
		dec.Outcome != EndFailed {
		t.Fatalf("ObserveAndSettle(empty) = %+v, %v", dec, err)
	}

	readErr := errors.New("read failed")
	if _, _, err := observeAndSettleWith(
		t.Context(), vendors, in,
		func(Vendors, ObserveInput) (Observation, error) {
			return Observation{}, readErr
		},
		StopRun,
	); !errors.Is(err, readErr) {
		t.Fatalf("first read error = %v", err)
	}

	// Alive within deadline -> EndWatch without calling StopRun.
	stopCalls := 0
	_, dec, err := observeAndSettleWith(
		t.Context(), vendors, in,
		func(Vendors, ObserveInput) (Observation, error) {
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
		t.Context(), vendors, expired,
		func(Vendors, ObserveInput) (Observation, error) {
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
		t.Context(), vendors, expired,
		func(Vendors, ObserveInput) (Observation, error) {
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
		t.Context(), vendors, expired,
		func(Vendors, ObserveInput) (Observation, error) {
			calls++
			if calls == 1 {
				return Observation{Alive: true, FormSpec: spec}, nil
			}
			return Observation{
				Alive: true, FormSpec: spec,
				EndedPresent: true, EndedValid: true,
				ExitCode: 0, EndedAt: expired.DeadlineAt.Add(-time.Second),
				OutputPresent: true, OutputValid: true,
				VendorSucceeded: true,
				ResultPresent:   true, ResultBytes: validReviewFormJSON(),
				ConversationID: "conv-late",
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
