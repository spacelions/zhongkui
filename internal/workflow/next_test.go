package workflow

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func expenseSteps() []Step {
	return []Step{
		{Name: "receipt", Kind: StepCheck},
		{Name: "policy check", Kind: StepJudge, After: []string{"receipt"}},
		{
			Name:     "second check",
			Kind:     StepJudge,
			After:    []string{"receipt"},
			Question: "needs a second check",
		},
	}
}

// TestNextDeterminismAndExpenseClaim proves determinism (same facts twice
// produce identical actions) and domain independence on a non-software expense
// claim with step names receipt, policy check, and second check.
func TestNextDeterminismAndExpenseClaim(t *testing.T) {
	now := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
	steps := expenseSteps()
	in1840 := Input{Head: "claim-17", Detail: "$1840"}
	in1480 := Input{Head: "claim-17", Detail: "$1480"}
	answers := map[string]Answer{
		"receipt":              {Kind: AnswerYes},
		"needs a second check": {Kind: AnswerYes, Reason: "$1,840 > $1,000"},
	}

	if (Input{}).Key() != "" || in1840.Key() != "8:claim-17:$1840" {
		t.Fatalf("Input.Key = (%q, %q)", (Input{}).Key(), in1840.Key())
	}

	first := Next(steps, now, in1840, answers, nil)
	second := Next(steps, now, in1840, answers, nil)
	if !slices.Equal(first, second) {
		t.Fatalf("non-deterministic Next:\nfirst:  %+v\nsecond: %+v",
			first, second)
	}
	if len(first) != 3 ||
		first[0].Kind != ActionDone || first[0].Step != "receipt" ||
		first[1].Kind != ActionStart || first[1].Step != "policy check" ||
		first[2].Kind != ActionStart || first[2].Step != "second check" {
		t.Fatalf("expense claim ready = %+v", first)
	}

	// Amount changes from $1,840 to $1,480 while both run -> stop all live.
	live := []StepRun{
		{ID: "run-z", Step: "extra-b", Input: in1840, State: RunRunning},
		{ID: "run-2", Step: "second check", Input: in1840, State: RunRunning},
		{ID: "run-1", Step: "policy check", Input: in1840, State: RunRunning},
		{ID: "run-a", Step: "extra-a", Input: in1840, State: RunRunning},
	}
	stops := Next(steps, now, in1480, answers, live)
	if len(stops) != 4 ||
		stops[0].Kind != ActionStop || stops[0].RunID != "run-1" ||
		stops[1].Kind != ActionStop || stops[1].RunID != "run-2" ||
		stops[2].Kind != ActionStop || stops[2].RunID != "run-a" ||
		stops[3].Kind != ActionStop || stops[3].RunID != "run-z" {
		t.Fatalf("stops on amount change = %+v", stops)
	}

	// Withdrawn claim (empty input) stops live runs with work-ended reason,
	// and returns nil when nothing is running.
	endStops := Next(steps, now, Input{}, nil, live[:1])
	if len(endStops) != 1 || endStops[0].Reason != "work has ended" {
		t.Fatalf("ended stops = %+v", endStops)
	}
	if got := Next(steps, now, Input{}, nil, nil); got != nil {
		t.Fatalf("empty input with no live runs = %+v, want nil", got)
	}
}

func TestApplyReconciled(t *testing.T) {
	if got := ApplyReconciled(nil, map[string]string{"r1": "u"}); got != nil {
		t.Fatalf("empty ApplyReconciled = %+v, want nil", got)
	}
	runs := []StepRun{
		{ID: "r1", Step: "policy check", State: RunPosting},
		{ID: "r2", Step: "second check", State: RunRunning},
	}
	got := ApplyReconciled(runs, map[string]string{
		"r1": "https://example/r1",
		"r2": "https://example/ignored",
	})
	if got[0].State != RunCompleted || got[0].Link != "https://example/r1" ||
		got[1].State != RunRunning || got[1].Link != "" ||
		runs[0].State != RunPosting {
		t.Fatalf("ApplyReconciled = %+v (orig=%+v)", got, runs)
	}
}

func TestNextRetriesPendingDeliveryAndInputReturn(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
	steps := []Step{
		{Name: "gate", Kind: StepCheck},
		{Name: "audit", Kind: StepJudge, After: []string{"gate"}},
		{Name: "followup", Kind: StepJudge, After: []string{"audit"}},
	}
	okAns := map[string]Answer{"gate": {Kind: AnswerYes}}
	in1 := Input{Head: "in-1", Detail: "v1"}
	in2 := Input{Head: "in-2", Detail: "v1"}

	// Pending delivery on current input blocks duplicate on same input,
	// while pending delivery on an old input allows starting on new input.
	postingSame := []StepRun{{
		ID: "p1", Step: "audit", Input: in1, State: RunPosting,
	}}
	got := Next(steps, t0, in1, okAns, postingSame)
	if got[1].Kind != ActionWait ||
		!strings.Contains(got[1].Reason, "delivery in progress") ||
		got[2].Kind != ActionWait {
		t.Fatalf("posting same input = %+v", got)
	}
	gotNew := Next(steps, t0, in2, okAns, postingSame)
	if gotNew[1].Kind != ActionStart {
		t.Fatalf("posting old input must not block new input: %+v", gotNew)
	}

	// Cancellation consumes 0 retry attempts.
	cancelled := []StepRun{{
		ID: "c1", Step: "audit", Input: in1, State: RunCancelled, Ended: t0,
	}}
	if g := Next(steps, t0, in1, okAns, cancelled); g[1].Kind != ActionStart {
		t.Fatalf("cancelled run consumed attempt: %+v", g)
	}

	// 1st failure -> 5 minute backoff (falls back to Started if Ended zero).
	fails := []StepRun{{
		ID: "f1", Step: "audit", Input: in1, State: RunFailed, Started: t0,
	}}
	got = Next(steps, t0.Add(4*time.Minute), in1, okAns, fails)
	if got[1].Kind != ActionWait || !got[1].Due.Equal(t0.Add(FirstRetryDelay)) {
		t.Fatalf("before 5m = %+v", got[1])
	}
	got = Next(steps, t0.Add(FirstRetryDelay), in1, okAns, fails)
	if got[1].Kind != ActionStart {
		t.Fatalf("at 5m = %+v, want ActionStart", got[1])
	}

	// 2nd failure -> 30 minute backoff.
	t1 := t0.Add(6 * time.Minute)
	fails = append(fails, StepRun{
		ID: "f2", Step: "audit", Input: in1, State: RunFailed, Ended: t1,
	})
	got = Next(steps, t1.Add(29*time.Minute), in1, okAns, fails)
	if got[1].Kind != ActionWait || !got[1].Due.Equal(t1.Add(SecondRetryDelay)) {
		t.Fatalf("before 30m = %+v", got[1])
	}
	got = Next(steps, t1.Add(SecondRetryDelay), in1, okAns, fails)
	if got[1].Kind != ActionStart {
		t.Fatalf("at 30m = %+v, want ActionStart", got[1])
	}

	// 3rd failure -> exhausted budget; new input gets fresh budget.
	fails = append(fails, StepRun{
		ID: "f3", Step: "audit", Input: in1, State: RunFailed,
		Ended: t1.Add(31 * time.Minute),
	})
	got = Next(steps, t1.Add(2*time.Hour), in1, okAns, fails)
	if got[1].Kind != ActionDone ||
		!strings.Contains(got[1].Reason, "exhausted") {
		t.Fatalf("after 3 failures = %+v, want exhausted Done", got[1])
	}
	gotFresh := Next(steps, t1.Add(2*time.Hour), in2, okAns, fails)
	if gotFresh[1].Kind != ActionStart {
		t.Fatalf("new input should have fresh budget: %+v", gotFresh[1])
	}

	// Completed on old input stays Done on return and unlocks downstream.
	completedOld := []StepRun{
		{
			ID: "ok1", Step: "audit", Input: in1, State: RunCompleted,
			Ended: t0, Reason: "changes needed",
		},
		{
			ID: "f-other", Step: "audit", Input: in2, State: RunFailed,
			Ended: t0.Add(time.Minute),
		},
	}
	got = Next(steps, t1, in1, okAns, completedOld)
	if got[1].Kind != ActionDone || got[2].Kind != ActionStart {
		t.Fatalf("completed input + downstream = %+v", got)
	}

	// Running on current input waits.
	runningSame := []StepRun{{
		ID: "r1", Step: "audit", Input: in1, State: RunRunning, Started: t0,
	}}
	if g := Next(steps, t1, in1, okAns, runningSame); g[1].Kind != ActionWait {
		t.Fatalf("running same input = %+v, want Wait", g)
	}
}

func TestNextAnswerKindsAndUnknownDependency(t *testing.T) {
	now := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
	steps := []Step{
		{Name: "chk", Kind: StepCheck},
		{Name: "baddep", Kind: StepJudge, After: []string{"missing"}},
		{Name: "opt", Kind: StepJudge, After: []string{"chk"}, Question: "q"},
	}
	in := Input{Head: "in"}

	got := Next(steps, now, in, nil, nil)
	if got[0].Kind != ActionNeed || got[1].Kind != ActionWait ||
		got[2].Kind != ActionWait {
		t.Fatalf("missing check answer = %+v", got)
	}

	for _, tc := range []struct {
		ans  AnswerKind
		want ActionKind
	}{
		{AnswerNeed, ActionNeed},
		{AnswerAsk, ActionAsk},
		{AnswerWait, ActionWait},
		{AnswerNo, ActionWait},
	} {
		g := Next(steps[:1], now, in, map[string]Answer{"chk": {Kind: tc.ans}}, nil)
		if g[0].Kind != tc.want {
			t.Errorf("check %q -> %q, want %q", tc.ans, g[0].Kind, tc.want)
		}
	}

	got = Next(steps, now, in, map[string]Answer{"chk": {Kind: AnswerYes}}, nil)
	if got[2].Kind != ActionNeed {
		t.Fatalf("missing question = %+v, want Need", got[2])
	}
	for _, tc := range []struct {
		ans  AnswerKind
		want ActionKind
	}{
		{AnswerNo, ActionDone},
		{AnswerNeed, ActionNeed},
		{AnswerAsk, ActionAsk},
		{AnswerWait, ActionWait},
	} {
		ans := map[string]Answer{
			"chk": {Kind: AnswerYes},
			"q":   {Kind: tc.ans},
		}
		g := Next(steps, now, in, ans, nil)
		if g[2].Kind != tc.want {
			t.Errorf("question %q -> %q, want %q", tc.ans, g[2].Kind, tc.want)
		}
	}
}
