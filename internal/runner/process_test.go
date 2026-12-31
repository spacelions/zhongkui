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
		`printf '{"session":"sess-9","done":true}\n'` + "\n"
	if err := os.WriteFile(prog, []byte(script), 0o700); err != nil {
		t.Fatal(err)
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

	fa := fakeAdapter{name: "alpha", program: prog}
	readReport := ai.NewRegistry(fa).ReadReport
	step := PreparedStep{
		program: ai.Program{
			Path: prog, Dir: runDir,
			Env: []string{"HOME=" + dir, "PATH=/usr/bin:/bin"},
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
	badStep.program.Path = "relative/prog"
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
		readReport, "alpha", "run-proc", outDir, runDir, pending.Identity,
	)
	if err != nil {
		t.Fatalf("ReadObservation: %v", err)
	}
	if obs.Alive || !obs.EndedPresent || !obs.EndedValid ||
		!obs.OutputPresent || !obs.OutputValid || !obs.AIDone ||
		obs.Session != "sess-9" || !obs.ResultPresent ||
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

// TestLaunchIsolatesEnvAndCapturesStreams checks that Launch starts exactly
// the prepared program: nothing runs before Release, the program gets the
// exact arguments, working directory and environment and ZERO host secrets,
// stdout and stderr are captured separately in private files, and the ended
// record is written.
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
printf '{"session":"sess-123","done":true,'
printf '"result":{"form":"zk review","version":1}}\n'
`
	if err := os.WriteFile(prog, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	adapter := fakeAdapter{name: "alpha", program: prog}
	aiProg := ai.Program{
		Path: prog,
		Args: []string{"--model", "model-1", "--print", "it's $HOME; *", ""},
		Dir:  workDir,
		Env: []string{
			"HOME=" + home, "PATH=/opt/extra/bin:/usr/bin:/bin",
			"TMPDIR=" + captureDir,
		},
	}
	outputDir := filepath.Join(t.TempDir(), "logs", "run-42")
	pending, err := Launch(
		t.Context(), PreparedStep{program: aiProg}, "run-42", outputDir,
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

	// The adapter reads its report where the session wrote it, and stderr is in
	// a file of its own.
	rep, err := adapter.ReadReport(outputDir, process.OutFile)
	if err != nil {
		t.Fatalf("Report: %v", err)
	}
	if !rep.Done || rep.Session != "sess-123" ||
		string(rep.Result) != `{"form":"zk review","version":1}` {
		t.Errorf("unexpected report: %+v", rep)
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
	if !slices.Equal(gotArgs, aiProg.Args) {
		t.Errorf("args:\ngot  %q\nwant %q", gotArgs, aiProg.Args)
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
	for _, required := range aiProg.Env {
		if !slices.Contains(strings.Split(envText, "\n"), required) {
			t.Errorf("missing %q in child env:\n%s", required, envText)
		}
	}
}

func TestReadObservationFinishesDuringLivenessCheck(t *testing.T) {
	outDir := t.TempDir()
	runDir := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(outDir, process.OutFile), nil, 0o600,
	); err != nil {
		t.Fatal(err)
	}
	spec := form.Spec{
		Form: form.Review, Version: form.Version, Reviewer: "Gemini", Round: 1,
	}
	pol := GatePolicy{
		RunID: "run-race", Vendor: "alpha", CheckoutDir: runDir,
		MaterialDir: runDir, TryScript: filepath.Join(runDir, "try.sh"),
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
	endedAt := time.Now().UTC().Round(0)
	readReport := ai.NewRegistry(fakeAdapter{name: "alpha"}).ReadReport
	obs, err := readObservationWith(readReport, ObserveInput{
		Vendor: "alpha", RunID: "run-race", OutputDir: outDir, RunDir: runDir,
	}, func(ProcessIdentity) (bool, error) {
		rawOut := `{"session":"s-race","done":true,"result":` +
			string(validReviewFormJSON()) + `}`
		if wErr := os.WriteFile(
			filepath.Join(outDir, process.OutFile), []byte(rawOut), 0o600,
		); wErr != nil {
			return false, wErr
		}
		rawEnd, mErr := json.Marshal(process.EndedRecord{
			RunID: "run-race", ExitCode: 0, EndedAt: endedAt,
		})
		if mErr != nil {
			return false, mErr
		}
		if wErr := os.WriteFile(
			filepath.Join(outDir, process.EndedFile), rawEnd, 0o600,
		); wErr != nil {
			return false, wErr
		}
		return false, nil
	})
	if err != nil {
		t.Fatalf("readObservationWith: %v", err)
	}
	dec := Settle(endedAt.Add(time.Second), endedAt.Add(RunTimeout), obs, false, "")
	if dec.Outcome != EndPosting || dec.Form == nil {
		t.Fatalf("Settle after race = %+v (obs=%+v), want EndPosting", dec, obs)
	}
}

func TestReadObservationEdgeCasesAndMissingGatePolicy(t *testing.T) {
	fa := fakeAdapter{name: "alpha"}
	readReport := ai.NewRegistry(fa).ReadReport

	// Nil readReport and unknown vendor return ErrVendor immediately.
	if _, err := ReadObservation(
		nil, "alpha", "run-1", t.TempDir(), t.TempDir(), ProcessIdentity{},
	); !errors.Is(err, ai.ErrVendor) {
		t.Fatalf("ReadObservation(nil readReport) = %v, want ErrVendor", err)
	}
	if _, err := ReadObservation(
		readReport, "unknown", "run-1", t.TempDir(), t.TempDir(),
		ProcessIdentity{},
	); !errors.Is(err, ai.ErrVendor) {
		t.Fatalf("ReadObservation(unknown vendor) = %v, want ErrVendor", err)
	}

	// ErrVendor from ReadReport propagates as a top-level ReadObservation error
	// rather than being stored in obs.OutputError.
	errVendorClients := ai.NewRegistry(fakeAdapter{
		name: "alpha",
		reportFn: func(string, string) (ai.Report, error) {
			return ai.Report{}, ai.ErrVendor
		},
	}).ReadReport
	if _, err := ReadObservation(
		errVendorClients, "alpha", "run-1", t.TempDir(), t.TempDir(),
		ProcessIdentity{},
	); !errors.Is(err, ai.ErrVendor) {
		t.Fatalf("ReadObservation(ReadReport ErrVendor) = %v, want ErrVendor", err)
	}

	// Report Result fallback + missing gate.json sets FormError so exited
	// run fails visibly instead of reaching posting.
	outDir := t.TempDir()
	runDir := t.TempDir()
	rawOut := `{"session":"s2","done":true,"result":` +
		string(validReviewFormJSON()) + `}`
	if err := os.WriteFile(
		filepath.Join(outDir, process.OutFile), []byte(rawOut), 0o600,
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
	_, dec, err := ObserveAndSettle(t.Context(), readReport, ObserveInput{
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
		readReport, "alpha", "run-nogate", outDir, runDir, ProcessIdentity{},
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
		readReport, "alpha", "run-nogate", outDir, runDir, ProcessIdentity{},
	)
	if err != nil || !strings.Contains(vendorMismatchObs.FormError, "vendor") {
		t.Fatalf("mismatched vendor obs = %+v, err=%v", vendorMismatchObs, err)
	}

	// Valid gate.json + unreadable symlink result.json sets FormError instead
	// of silently falling back to Report.Result.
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
		readReport, "alpha", "run-nogate", outDir, runDir, ProcessIdentity{},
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
	// Unreadable symlink result.json with NO report result still fails with
	// the result.json read error rather than "no result form".
	noStructOut := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(noStructOut, process.OutFile),
		[]byte(`{"session":"s4","done":true}`), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(noStructOut, process.EndedFile), rawEnd, 0o600,
	); err != nil {
		t.Fatal(err)
	}
	symNoStructObs, err := ReadObservation(
		readReport, "alpha", "run-nogate", noStructOut, runDir, ProcessIdentity{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if dec := Settle(
		endedAt, endedAt.Add(RunTimeout), symNoStructObs, false, "",
	); dec.Outcome != EndFailed ||
		!strings.Contains(dec.Reason, "reading result.json:") {
		t.Fatalf("symlink result.json without report result settled as %+v", dec)
	}
	_ = os.Remove(resPath)

	// Conflicting verdicts between result.json and report result fail visibly;
	// agreeing verdicts succeed cleanly; invalid result.json passes through
	// without conflict error.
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
		readReport, "alpha", "run-nogate", outDir, runDir, ProcessIdentity{},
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
		readReport, "alpha", "run-nogate", outDir, runDir, ProcessIdentity{},
	)
	if err != nil || agreeObs.FormError != "" {
		t.Fatalf("agreeing forms obs = %+v, err=%v", agreeObs, err)
	}
	partialOutDir := t.TempDir()
	partialOut := `{"session":"s3","done":true,` +
		`"result":{"verdict":"changes needed"}}`
	if err := os.WriteFile(
		filepath.Join(partialOutDir, process.OutFile), []byte(partialOut), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	partialObs, err := ReadObservation(
		readReport, "alpha", "run-nogate", partialOutDir, runDir, ProcessIdentity{},
	)
	if err != nil || !strings.Contains(partialObs.FormError, "disagrees") {
		t.Fatalf("partial result conflict obs = %+v, err=%v", partialObs, err)
	}
	if err := os.WriteFile(resPath, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	invalidResObs, err := ReadObservation(
		readReport, "alpha", "run-nogate", outDir, runDir, ProcessIdentity{},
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
		readReport, "alpha", "run-x", outDir, "", ProcessIdentity{},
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
		readReport, ObserveInput{
			Vendor: "alpha", RunID: "run-x", OutputDir: outDir, RunDir: runDir,
		},
		func(ProcessIdentity) (bool, error) { return false, aliveErr },
	); !errors.Is(err, aliveErr) {
		t.Fatalf("readObservationWith IsAlive error = %v", err)
	}

	// Corrupt out.json sets OutputError; missing outputDir leaves absent.
	badOut := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(badOut, process.OutFile), []byte("not-json"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	var o1 Observation
	if _, err := readOutputArtifact(readReport, "alpha", badOut, &o1); err != nil {
		t.Fatalf("corrupt out.json unexpected top-level err: %v", err)
	}
	if !o1.OutputPresent || o1.OutputValid || o1.OutputError == "" {
		t.Errorf("corrupt out.json: %+v", o1)
	}
	var o2 Observation
	if _, err := readOutputArtifact(
		readReport, "alpha", filepath.Join(t.TempDir(), "absent"), &o2,
	); err != nil {
		t.Fatalf("absent outDir unexpected top-level err: %v", err)
	}
	if o2.OutputPresent {
		t.Errorf("absent outDir marked present: %+v", o2)
	}
}

func TestObserveAndSettleAllPaths(t *testing.T) {
	now := time.Now().UTC().Round(0)
	readReport := ai.NewRegistry(fakeAdapter{name: "alpha"}).ReadReport
	spec := form.Spec{
		Form: form.Review, Version: form.Version, Reviewer: "Gemini", Round: 1,
	}
	in := ObserveInput{
		Vendor: "alpha", RunID: "run-o", OutputDir: t.TempDir(),
		RunDir: t.TempDir(), DeadlineAt: now.Add(RunTimeout),
	}
	if _, dec, err := ObserveAndSettle(t.Context(), readReport, in); err != nil ||
		dec.Outcome != EndFailed {
		t.Fatalf("ObserveAndSettle(empty) = %+v, %v", dec, err)
	}

	readErr := errors.New("read failed")
	if _, _, err := observeAndSettleWith(
		t.Context(), readReport, in,
		func(ReadReport, ObserveInput) (Observation, error) {
			return Observation{}, readErr
		},
		StopRun,
	); !errors.Is(err, readErr) {
		t.Fatalf("first read error = %v", err)
	}

	// Alive within deadline -> EndWatch without calling StopRun.
	stopCalls := 0
	_, dec, err := observeAndSettleWith(
		t.Context(), readReport, in,
		func(ReadReport, ObserveInput) (Observation, error) {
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
		t.Context(), readReport, expired,
		func(ReadReport, ObserveInput) (Observation, error) {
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
		t.Context(), readReport, expired,
		func(ReadReport, ObserveInput) (Observation, error) {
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
		t.Context(), readReport, expired,
		func(ReadReport, ObserveInput) (Observation, error) {
			calls++
			if calls == 1 {
				return Observation{Alive: true, FormSpec: spec}, nil
			}
			return Observation{
				Alive: true, FormSpec: spec,
				EndedPresent: true, EndedValid: true,
				ExitCode: 0, EndedAt: expired.DeadlineAt.Add(-time.Second),
				OutputPresent: true, OutputValid: true,
				AIDone:        true,
				ResultPresent: true, ResultBytes: validReviewFormJSON(),
				Session: "sess-late",
			}, nil
		},
		func(context.Context, ProcessIdentity) (StopResult, error) {
			return StopResult{Stopped: true}, nil
		},
	)
	if err != nil || dec.Outcome != EndPosting ||
		obs.Session != "sess-late" {
		t.Fatalf("EndStop re-observe = obs:%+v dec:%+v err:%v", obs, dec, err)
	}
}
