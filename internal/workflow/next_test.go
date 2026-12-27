package workflow

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestNextDeterminismAndExpenseClaim satisfies SPA-283 §9's focused check:
// same facts twice produce identical actions, and Next works identically on
// a non-software expense claim with completely different step names.
func TestNextDeterminismAndExpenseClaim(t *testing.T) {
	now := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
	steps := []Step{
		{Name: "receipt", Kind: StepCheck},
		{Name: "policy check", Kind: StepJudge, After: []string{"receipt"}},
		{
			Name:     "second check",
			Kind:     StepJudge,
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

	// Amount changes from $1,840 to $1,480 while both run -> stop both.
	live := []StepRun{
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

	// Claim withdrawn (empty input) with nothing running -> nil.
	if got := Next(steps, now, "", nil, nil); got != nil {
		t.Fatalf("empty input with no live runs = %+v, want nil", got)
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

	// Pending delivery on current input blocks duplicate on same input,
	// while pending delivery on an old input allows starting on new input.
	postingSame := []StepRun{{
		ID: "p1", Step: "audit", Input: "in-1", State: RunPosting,
	}}
	got := Next(steps, t0, "in-1", okAns, postingSame)
	if got[1].Kind != ActionWait ||
		!strings.Contains(got[1].Reason, "delivery in progress") ||
		got[2].Kind != ActionWait {
		t.Fatalf("posting same input = %+v", got)
	}
	gotNew := Next(steps, t0, "in-2", okAns, postingSame)
	if gotNew[1].Kind != ActionStart {
		t.Fatalf("posting old input must not block new input: %+v", gotNew)
	}

	// Cancellation consumes 0 retry attempts.
	cancelled := []StepRun{{
		ID: "c1", Step: "audit", Input: "in-1", State: RunCancelled, Ended: t0,
	}}
	g := Next(steps, t0, "in-1", okAns, cancelled)
	if g[1].Kind != ActionStart {
		t.Fatalf("cancelled run consumed attempt: %+v", g)
	}

	// 1st failure -> 5 minute backoff (falls back to Started if Ended zero).
	fails := []StepRun{{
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
	fails = append(fails, StepRun{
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
	fails = append(fails, StepRun{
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
		t.Fatalf("new input should have fresh budget: %+v", gotFresh[1])
	}

	// Completed on old input (even with changes needed, and even after
	// moving to in-2 and returning to in-1) stays Done and satisfies
	// downstream StepJudge dependency.
	completedOld := []StepRun{
		{
			ID: "ok1", Step: "audit", Input: "in-1", State: RunCompleted,
			Ended: t0, Reason: "changes needed",
		},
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
	runningSame := []StepRun{{
		ID: "r1", Step: "audit", Input: "in-1", State: RunRunning, Started: t0,
	}}
	g = Next(steps, t1, "in-1", okAns, runningSame)
	if g[1].Kind != ActionWait {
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

	// Missing check answer -> ActionNeed; dependent waits.
	got := Next(steps, now, "in", nil, nil)
	if got[0].Kind != ActionNeed || got[1].Kind != ActionWait ||
		got[2].Kind != ActionWait {
		t.Fatalf("missing check answer = %+v", got)
	}

	// Check Need / Ask / Wait map directly.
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

	// Missing question answer -> ActionNeed; question No/Need/Ask/Wait map.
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

func TestDecidePRWorkflowEndToEnd(t *testing.T) {
	now := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
	f := basePRFacts()
	f.Settings.Value = validSettingsWithScanTOML
	f.CheckAttempts = []CheckAttempt{
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: now,
		},
		{
			Kind: CheckRun, Name: "Protected files", AppID: 6324361,
			Status: "COMPLETED", Conclusion: "FAILURE", CompletedAt: now,
		},
	}

	// 1. Cheap facts + CI pass, diff absent -> ActionNeed diff.
	dec := DecidePR(now, f)
	if len(dec.Actions) != 1 || dec.Actions[0].Kind != ActionNeed {
		t.Fatalf("missing diff = %+v, want ActionNeed", dec)
	}

	// 2. Auth code changed -> both review and security review start in order.
	f.Diff = Fact[DiffEvidence]{
		Presence: Known,
		Value: DiffEvidence{
			MainSHA: f.MainSHA, HeadSHA: f.HeadSHA, MergeBase: f.MainSHA,
			ChangedFiles: []string{"internal/auth/key.go"},
		},
	}
	dec = DecidePR(now, f)
	if dec.Path != PathFull || len(dec.Actions) != 3 ||
		dec.Actions[1].Kind != ActionStart || dec.Actions[1].Step != StepReview ||
		dec.Actions[2].Kind != ActionStart ||
		dec.Actions[2].Step != StepSecurityReview {
		t.Fatalf("auth PR = %+v", dec)
	}

	// 3. Docs-only PR skips reviews.
	docsPR := f
	docsPR.Diff.Value.ChangedFiles = []string{"README.md"}
	if d := DecidePR(now, docsPR); !d.Skipped ||
		d.Path != PathSkip || d.Actions[0].Kind != ActionDone {
		t.Fatalf("docs PR = %+v, want Skipped", d)
	}

	// 4. CI failing waits before diff fetch.
	ciFail := f
	ciFail.CheckAttempts = slices.Clone(f.CheckAttempts)
	ciFail.CheckAttempts[0].Conclusion = "FAILURE"
	ciFail.Diff = Fact[DiffEvidence]{Presence: Absent}
	if d := DecidePR(now, ciFail); d.Actions[0].Kind != ActionWait ||
		!strings.Contains(d.WaitReason, "Lint") {
		t.Fatalf("CI fail = %+v, want Wait on Lint", d)
	}

	// 5. Head commit change stops running reviews immediately.
	oldInput := Input{HeadSHA: "oldsha", Criteria: dec.Input.Criteria}
	headChanged := ciFail
	headChanged.Runs = []ReviewRun{{
		ID: "live-1", Role: StepReview, Round: 1, Input: oldInput,
		State: RunRunning, Started: now,
	}}
	if d := DecidePR(now, headChanged); len(d.Actions) != 1 ||
		d.Actions[0].Kind != ActionStop ||
		d.Actions[0].Reason != "head commit changed" {
		t.Fatalf("head change stop = %+v", d)
	}

	// 6. Criteria change while both run stops both.
	critChanged := f
	critChanged.Runs = []ReviewRun{
		{
			ID: "live-sec", Role: StepSecurityReview, Round: 1,
			Input: Input{HeadSHA: f.HeadSHA, Criteria: "old criteria"},
			State: RunRunning, Started: now,
		},
		{
			ID: "live-rev", Role: StepReview, Round: 1,
			Input: Input{HeadSHA: f.HeadSHA, Criteria: "old criteria"},
			State: RunRunning, Started: now,
		},
	}
	if d := DecidePR(now, critChanged); len(d.Actions) != 2 ||
		d.Actions[0].RunID != "live-rev" ||
		d.Actions[1].RunID != "live-sec" ||
		d.Actions[0].Reason != "acceptance criteria changed" {
		t.Fatalf("criteria change stops = %+v", d)
	}

	// 7. Ended (merged) PR stops live runs with merged reason.
	merged := f
	merged.State = "MERGED"
	merged.Runs = []ReviewRun{{
		ID: "live-1", Role: StepReview, Round: 1, Input: dec.Input,
		State: RunRunning, Started: now,
	}}
	if d := DecidePR(now, merged); !d.Ended || len(d.Actions) != 1 ||
		d.Actions[0].Kind != ActionStop ||
		d.Actions[0].Reason != "pull request is merged" {
		t.Fatalf("merged PR = %+v", d)
	}

	// 8. Reconciled posting primary with security=yes immediately starts 5b.
	reconcilePR := f
	reconcilePR.Diff.Value.ChangedFiles = []string{"internal/plain/a.go"}
	reconcilePR.Runs = []ReviewRun{{
		ID: "post-1", Role: StepReview, Round: 1, Input: dec.Input,
		State: RunPosting, Marker: "mk1", SecuritySignal: SignalYes,
		SecurityReason: "sensitive",
	}}
	reconcilePR.Reviews = []SubmittedReview{{
		ID: "gh1", ViewerDidAuthor: true, State: "COMMENTED",
		CommitOID: f.HeadSHA, URL: "https://gh/1",
		Body: "**Round 1 review (Gemini)**\n<!-- zk:review-receipt:mk1 -->",
	}}
	if d := DecidePR(now, reconcilePR); d.Actions[1].Kind != ActionDone ||
		d.Actions[2].Kind != ActionStart {
		t.Fatalf("reconciled posting = %+v", d)
	}

	// 9. Non-ready Ask and Blocked decisions plus empty Input.Key.
	askPR := f
	askPR.Issue.Description = "no criteria"
	if d := DecidePR(now, askPR); d.Actions[0].Kind != ActionAsk {
		t.Fatalf("ask PR = %+v, want ActionAsk", d)
	}
	forkPR := f
	forkPR.Fork.Value = true
	if d := DecidePR(now, forkPR); d.Actions[0].Kind != ActionWait {
		t.Fatalf("fork PR = %+v, want ActionWait", d)
	}
	if (Input{}).Key() != "" {
		t.Fatal("empty Input.Key should be empty")
	}
}
