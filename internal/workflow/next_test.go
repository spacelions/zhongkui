package workflow

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestNextDeterminismAndExpenseClaim proves determinism (same facts twice
// produce identical actions) and domain independence on a non-software expense
// claim with steps receipt, policy check, and second check.
func TestNextDeterminismAndExpenseClaim(t *testing.T) {
	now := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
	steps := []Step{
		{Name: "receipt", Kind: StepCheck},
		{Name: "policy check", Kind: StepTask, After: []string{"receipt"}},
		{
			Name:     "second check",
			Kind:     StepTask,
			After:    []string{"receipt"},
			Question: "needs a second check",
		},
	}
	answers := map[string]Answer{
		"receipt":              {Kind: AnswerYes},
		"needs a second check": {Kind: AnswerYes, Reason: "$1,840 > $1,000"},
	}

	first := Next(steps, now, "claim-17:$1840", answers, nil)
	second := Next(steps, now, "claim-17:$1840", answers, nil)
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

	// Amount changes from $1,840 to $1,480 while tasks run -> stop all live.
	live := []Run{
		{ID: "run-z", Step: "extra-b", Input: "claim-17:$1840", State: RunRunning},
		{
			ID: "run-2", Step: "second check", Input: "claim-17:$1840",
			State: RunRunning,
		},
		{
			ID: "run-1", Step: "policy check", Input: "claim-17:$1840",
			State: RunRunning,
		},
		{ID: "run-a", Step: "extra-a", Input: "claim-17:$1840", State: RunRunning},
	}
	stops := Next(steps, now, "claim-17:$1480", answers, live)
	if len(stops) != 4 ||
		stops[0].Kind != ActionStop || stops[0].RunID != "run-1" ||
		stops[1].Kind != ActionStop || stops[1].RunID != "run-2" ||
		stops[2].Kind != ActionStop || stops[2].RunID != "run-a" ||
		stops[3].Kind != ActionStop || stops[3].RunID != "run-z" {
		t.Fatalf("stops on amount change = %+v", stops)
	}

	// Claim withdrawn (empty input) stops live runs and returns nil when idle.
	endStops := Next(steps, now, "", nil, live[:1])
	if len(endStops) != 1 || endStops[0].Reason != "work has ended" {
		t.Fatalf("ended stops = %+v", endStops)
	}
	if got := Next(steps, now, "", nil, nil); got != nil {
		t.Fatalf("empty input with no live runs = %+v, want nil", got)
	}
}

func TestNextRetriesFinishingAndInputReturn(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
	steps := []Step{
		{Name: "gate", Kind: StepCheck},
		{Name: "audit", Kind: StepTask, After: []string{"gate"}},
		{Name: "followup", Kind: StepTask, After: []string{"audit"}},
	}
	okAns := map[string]Answer{"gate": {Kind: AnswerYes}}

	// Finishing run on current input prevents duplicate on same input, while a
	// finishing run on an older input does not block a new input.
	finishing := []Run{{
		ID: "p1", Step: "audit", Input: "in-1", State: RunFinishing,
	}}
	got := Next(steps, t0, "in-1", okAns, finishing)
	if got[1].Kind != ActionWait ||
		!strings.Contains(got[1].Reason, "finishing on current input") ||
		got[2].Kind != ActionWait {
		t.Fatalf("finishing same input = %+v", got)
	}
	gotNew := Next(steps, t0, "in-2", okAns, finishing)
	if gotNew[1].Kind != ActionStart {
		t.Fatalf("finishing old input must not block new input: %+v", gotNew)
	}

	// Cancellation consumes 0 retry attempts.
	cancelled := []Run{{
		ID: "c1", Step: "audit", Input: "in-1", State: RunCancelled, Ended: t0,
	}}
	if g := Next(steps, t0, "in-1", okAns, cancelled); g[1].Kind != ActionStart {
		t.Fatalf("cancelled run consumed attempt: %+v", g)
	}

	// 1st failure -> 5 minute backoff (falls back to Started if Ended zero).
	fails := []Run{{
		ID: "f1", Step: "audit", Input: "in-1", State: RunFailed, Started: t0,
	}}
	got = Next(steps, t0.Add(4*time.Minute), "in-1", okAns, fails)
	if got[1].Kind != ActionWait || !got[1].Due.Equal(t0.Add(FirstRetryDelay)) {
		t.Fatalf("before 5m = %+v", got[1])
	}
	got = Next(steps, t0.Add(FirstRetryDelay), "in-1", okAns, fails)
	if got[1].Kind != ActionStart {
		t.Fatalf("at 5m = %+v, want ActionStart", got[1])
	}

	// 2nd failure -> 30 minute backoff.
	t1 := t0.Add(6 * time.Minute)
	fails = append(fails, Run{
		ID: "f2", Step: "audit", Input: "in-1", State: RunFailed, Ended: t1,
	})
	got = Next(steps, t1.Add(29*time.Minute), "in-1", okAns, fails)
	if got[1].Kind != ActionWait || !got[1].Due.Equal(t1.Add(SecondRetryDelay)) {
		t.Fatalf("before 30m = %+v", got[1])
	}
	got = Next(steps, t1.Add(SecondRetryDelay), "in-1", okAns, fails)
	if got[1].Kind != ActionStart {
		t.Fatalf("at 30m = %+v, want ActionStart", got[1])
	}

	// 3rd failure -> exhausted budget; new input gets fresh budget.
	fails = append(fails, Run{
		ID: "f3", Step: "audit", Input: "in-1", State: RunFailed,
		Ended: t1.Add(31 * time.Minute),
	})
	got = Next(steps, t1.Add(2*time.Hour), "in-1", okAns, fails)
	if got[1].Kind != ActionDone ||
		!strings.Contains(got[1].Reason, "exhausted") {
		t.Fatalf("after 3 failures = %+v, want exhausted Done", got[1])
	}
	gotFresh := Next(steps, t1.Add(2*time.Hour), "in-2", okAns, fails)
	if gotFresh[1].Kind != ActionStart {
		t.Fatalf("new input should have fresh budget: %+v", gotFresh)
	}

	// Completed on old input stays Done on return and unlocks downstream.
	completedOld := []Run{
		{ID: "ok1", Step: "audit", Input: "in-1", State: RunCompleted, Ended: t0},
		{
			ID: "f-other", Step: "audit", Input: "in-2", State: RunFailed,
			Ended: t0.Add(time.Minute),
		},
	}
	got = Next(steps, t1, "in-1", okAns, completedOld)
	if got[1].Kind != ActionDone || got[2].Kind != ActionStart {
		t.Fatalf("completed input + downstream = %+v", got)
	}

	// Running on current input waits.
	runningSame := []Run{{
		ID: "r1", Step: "audit", Input: "in-1", State: RunRunning, Started: t0,
	}}
	if g := Next(steps, t1, "in-1", okAns, runningSame); g[1].Kind != ActionWait {
		t.Fatalf("running same input = %+v, want Wait", g)
	}
}

func TestNextAnswerKindsAndUnknownDependency(t *testing.T) {
	now := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
	steps := []Step{
		{Name: "chk", Kind: StepCheck},
		{Name: "baddep", Kind: StepTask, After: []string{"missing"}},
		{Name: "opt", Kind: StepTask, After: []string{"chk"}, Question: "q"},
	}

	got := Next(steps, now, "in", nil, nil)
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
		g := Next(steps[:1], now, "in", map[string]Answer{"chk": {Kind: tc.ans}}, nil)
		if g[0].Kind != tc.want {
			t.Errorf("check %q -> %q, want %q", tc.ans, g[0].Kind, tc.want)
		}
	}

	got = Next(steps, now, "in", map[string]Answer{"chk": {Kind: AnswerYes}}, nil)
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
		g := Next(steps, now, "in", ans, nil)
		if g[2].Kind != tc.want {
			t.Errorf("question %q -> %q, want %q", tc.ans, g[2].Kind, tc.want)
		}
	}
}

func TestNextOptionalPrerequisiteAndCycleGuard(t *testing.T) {
	now := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)

	// 3-step expense claim: receipt -> second check (if >$1000) -> pay.
	steps := []Step{
		{Name: "receipt", Kind: StepCheck},
		{
			Name:     "second check",
			Kind:     StepTask,
			After:    []string{"receipt"},
			Question: "over $1000",
		},
		{Name: "pay", Kind: StepTask, After: []string{"second check"}},
	}

	// receipt=yes and over $1000=no -> second check is Done and pay Starts.
	got := Next(steps, now, "claim-9:$400", map[string]Answer{
		"receipt":    {Kind: AnswerYes},
		"over $1000": {Kind: AnswerNo, Reason: "under limit"},
	}, nil)
	if len(got) != 3 ||
		got[0].Kind != ActionDone ||
		got[1].Kind != ActionDone ||
		got[2].Kind != ActionStart {
		t.Fatalf("optional dep skipped with receipt yes = %+v", got)
	}

	// receipt=wait and over $1000=no -> pay must still Wait (receipt unmet).
	got = Next(steps, now, "claim-9:$400", map[string]Answer{
		"receipt":    {Kind: AnswerWait, Reason: "receipt pending"},
		"over $1000": {Kind: AnswerNo, Reason: "under limit"},
	}, nil)
	if len(got) != 3 ||
		got[0].Kind != ActionWait ||
		got[1].Kind != ActionWait ||
		got[2].Kind != ActionWait {
		t.Fatalf("optional dep skipped with receipt wait = %+v", got)
	}

	// Malformed cyclic After graph returns ActionWait without recursing forever.
	cyclic := []Step{
		{Name: "a", Kind: StepTask, After: []string{"b"}, Question: "qa"},
		{Name: "b", Kind: StepTask, After: []string{"a"}, Question: "qb"},
	}
	got = Next(cyclic, now, "in", map[string]Answer{
		"qa": {Kind: AnswerNo},
		"qb": {Kind: AnswerNo},
	}, nil)
	if len(got) != 2 || got[0].Kind != ActionWait || got[1].Kind != ActionWait {
		t.Fatalf("cyclic After graph = %+v, want ActionWait for both", got)
	}
}
