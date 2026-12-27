package workflow

import (
	"testing"
	"time"
)

func TestProjectLinesLegacySkippedEndedStoppingAndNoJudges(t *testing.T) {
	now := time.Date(2026, 12, 27, 11, 52, 0, 0, time.UTC)
	steps := expenseSteps()

	if got := ProjectLines(
		now, steps, Decision{Legacy: true}, nil, nil,
	); got != nil {
		t.Fatalf("legacy lines = %+v, want nil", got)
	}
	if got := ProjectLines(
		now, steps, Decision{Skipped: true}, nil, nil,
	); got != nil {
		t.Fatalf("skipped lines = %+v, want nil", got)
	}
	if got := ProjectLines(
		now, steps, Decision{Ended: true}, nil, nil,
	); got != nil {
		t.Fatalf("ended idle lines = %+v, want nil", got)
	}
	checkOnly := []Step{{Name: "receipt", Kind: StepCheck}}
	if got := ProjectLines(
		now, checkOnly, Decision{WaitReason: "missing receipt"}, nil, nil,
	); got != nil {
		t.Fatalf("check-only preStep lines = %+v, want nil", got)
	}

	runs := []StepRun{
		{
			ID: "r1", Step: "policy check", Round: 2, Vendor: "auditor",
			Input: Input{Head: "claim-17", Detail: "$1840"}, State: RunRunning,
			Started: now.Add(-time.Minute),
		},
		{
			ID: "r0", Step: "policy check", Round: 1,
			Input: Input{Head: "claim-17", Detail: "$1000"}, State: RunCompleted,
		},
	}
	stopDec := Decision{
		WaitReason: "amount changed",
		Actions:    []Action{{Kind: ActionStop, Step: "policy check", RunID: "r1"}},
	}
	got := ProjectLines(now, steps, stopDec, runs, nil)
	if len(got) != 1 || got[0].Step != "policy check" ||
		got[0].Status != LineRunning || got[0].Reason != "amount changed" ||
		!got[0].Since.Equal(now.Add(-time.Minute)) {
		t.Fatalf("stopping lines = %+v", got)
	}
}

func TestProjectLinesExpenseClaimWaitPreservationAndStaleHiding(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 11, 50, 0, 0, time.UTC)
	t2 := t1.Add(3 * time.Minute)
	steps := expenseSteps()
	c1 := Input{Head: "claim-17", Detail: "$1840"}
	c2 := Input{Head: "claim-17", Detail: "$1480"}

	if got := ProjectLines(t1, steps, Decision{}, nil, nil); got != nil {
		t.Fatalf("empty pre-step = %+v, want nil", got)
	}
	askDec := Decision{
		Vendor: "auditor", WaitReason: "receipt unreadable",
		Actions: []Action{{Kind: ActionAsk, Step: "policy check"}},
	}
	askLines := ProjectLines(t1, steps, askDec, nil, nil)
	if len(askLines) != 1 || askLines[0].Step != "policy check" ||
		askLines[0].Status != LineBlocked || !askLines[0].Since.Equal(t1) {
		t.Fatalf("askLines = %+v", askLines)
	}

	// Same input + same reason at t2 preserves t1 wait timestamp.
	waitDec := Decision{
		HasInput: true, Input: c1, Vendor: "auditor",
		WaitReason: "waiting for receipt",
		Actions:    []Action{{Kind: ActionWait, Step: "receipt"}},
	}
	wait1 := ProjectLines(t1, steps, waitDec, nil, nil)
	wait2 := ProjectLines(t2, steps, waitDec, nil, wait1)
	if len(wait2) != 1 || wait2[0].Status != LineWaiting ||
		!wait2[0].Since.Equal(t1) || wait2[0].Since.Location() != time.UTC {
		t.Fatalf("preserved wait = %+v, want UTC Since=%v", wait2, t1)
	}

	// Reason changes on same input -> new timestamp t2.
	waitOther := waitDec
	waitOther.WaitReason = "waiting for manager"
	wait3 := ProjectLines(t2, steps, waitOther, nil, wait1)
	if !wait3[0].Since.Equal(t2) {
		t.Fatalf("changed reason Since = %v, want %v", wait3[0].Since, t2)
	}

	// Completed verdict on c1 is hidden immediately when input changes to c2.
	completedC1 := []StepRun{{
		ID: "r1", Step: "policy check", Round: 1, Vendor: "auditor",
		Input: c1, State: RunCompleted, Verdict: "approved",
		Started: t1, Ended: t1.Add(time.Minute), FindingCount: 0,
		Link: "https://claims/r1",
	}}
	readyC1 := Decision{
		HasInput: true, StepsReady: true, Input: c1, Vendor: "auditor",
		Rounds: RoundPlan{
			NextRound: map[string]int{"policy check": 1, "second check": 1},
		},
		Actions: []Action{
			{Kind: ActionDone, Step: "receipt"},
			{Kind: ActionDone, Step: "policy check"},
			{Kind: ActionDone, Step: "second check"},
		},
	}
	doneLines := ProjectLines(
		t1.Add(2*time.Minute), steps, readyC1, completedC1, nil,
	)
	if len(doneLines) != 1 || doneLines[0].Status != LineCompleted ||
		doneLines[0].Verdict != "approved" ||
		doneLines[0].Link != "https://claims/r1" {
		t.Fatalf("completed c1 lines = %+v", doneLines)
	}

	// Input changes to c2 -> old verdict disappears immediately, and optional
	// gated step "second check" waiting with 0 failures stays quiet.
	readyC2 := Decision{
		HasInput: true, StepsReady: true, Input: c2, Vendor: "auditor",
		Rounds: RoundPlan{
			NextRound: map[string]int{"policy check": 2, "second check": 2},
		},
		Actions: []Action{
			{Kind: ActionDone, Step: "receipt"},
			{Kind: ActionStart, Step: "policy check"},
			{
				Kind: ActionWait, Step: "second check",
				Reason: "waiting for policy check",
			},
		},
	}
	c2Lines := ProjectLines(t2, steps, readyC2, completedC1, doneLines)
	if len(c2Lines) != 1 || c2Lines[0].Step != "policy check" ||
		c2Lines[0].Status != LineWaiting || c2Lines[0].Verdict != "" ||
		c2Lines[0].Link != "" || c2Lines[0].Reason != "waiting for a place" ||
		c2Lines[0].Round != 2 || !c2Lines[0].Since.Equal(t2) {
		t.Fatalf("stale verdict must hide on c2: %+v", c2Lines)
	}
}

func TestProjectLinesRunningPostingRetryExhaustedAndAsk(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 11, 52, 0, 0, time.UTC)
	steps := expenseSteps()
	c1 := Input{Head: "claim-17", Detail: "$1840"}

	dec := Decision{
		HasInput: true, StepsReady: true, Input: c1, Vendor: "auditor",
		Rounds: RoundPlan{
			NextRound: map[string]int{"policy check": 2, "second check": 2},
		},
		Actions: []Action{
			{Kind: ActionDone, Step: "receipt"},
			{Kind: ActionWait, Step: "policy check"},
			{Kind: ActionWait, Step: "second check"},
		},
	}
	runningAndPosting := []StepRun{
		{
			ID: "r1", Step: "policy check", Round: 2, Vendor: "auditor",
			Input: c1, State: RunRunning, Started: t0,
		},
		{
			ID: "s1", Step: "second check", Round: 2, Vendor: "auditor",
			Input: c1, State: RunPosting, Started: t0,
			PostRetryAt: t0.Add(5 * time.Minute),
		},
	}
	got := ProjectLines(t0.Add(time.Minute), steps, dec, runningAndPosting, nil)
	if len(got) != 2 ||
		got[0].Status != LineRunning || !got[0].Since.Equal(t0) ||
		got[1].Status != LinePosting || got[1].Reason != "posting result" ||
		!got[1].Since.Equal(t0) ||
		!got[1].RetryAt.Equal(t0.Add(5*time.Minute)) {
		t.Fatalf("running+posting = %+v", got)
	}

	// Exhausted failures on policy check (3) and retry wait on second check (1).
	retryDue := t0.Add(6 * time.Minute)
	failRuns := []StepRun{
		{
			ID: "f1", Step: "policy check", Round: 2, Input: c1,
			State: RunFailed, Ended: t0,
		},
		{
			ID: "f2", Step: "policy check", Round: 2, Input: c1,
			State: RunFailed, Ended: t0,
		},
		{
			ID: "f3", Step: "policy check", Round: 2, Input: c1, State: RunFailed,
			Ended: t0.Add(time.Minute), Reason: "invalid output",
		},
		{
			ID: "sf1", Step: "second check", Round: 2, Input: c1,
			State: RunFailed, Ended: t0.Add(time.Minute), Reason: "timeout",
		},
	}
	failDec := dec
	failDec.Actions = []Action{
		{Kind: ActionDone, Step: "receipt"},
		{Kind: ActionDone, Step: "policy check", Reason: "exhausted"},
		{
			Kind: ActionWait, Step: "second check",
			Reason: "waiting to retry after failed attempt 1", Due: retryDue,
		},
	}
	got = ProjectLines(t0.Add(2*time.Minute), steps, failDec, failRuns, nil)
	if len(got) != 2 ||
		got[0].Status != LineFailed || got[0].Attempts != 3 ||
		got[0].Reason != "invalid output" ||
		got[1].Status != LineWaiting || got[1].Attempts != 1 ||
		!got[1].RetryAt.Equal(retryDue) {
		t.Fatalf("exhausted+retry = %+v", got)
	}

	askStepDec := dec
	askStepDec.Actions = []Action{
		{Kind: ActionAsk, Step: "policy check", Reason: "needs clarification"},
	}
	got = ProjectLines(t0, steps, askStepDec, nil, nil)
	if len(got) != 1 || got[0].Status != LineBlocked {
		t.Fatalf("ask step line = %+v", got)
	}
}

func TestProjectLinesPreStepKeepsLiveAndCurrentRuns(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 11, 52, 0, 0, time.UTC)
	t1 := t0.Add(2 * time.Minute)
	steps := expenseSteps()
	c1 := Input{Head: "h1", Detail: "d1"}
	c2 := Input{Head: "h2", Detail: "d1"}

	// Prerequisite check rerunning (HasInput=true, StepsReady=false) keeps
	// live running step with its round and start time.
	rerunDec := Decision{
		HasInput: true, Input: c1, Vendor: "auditor",
		WaitReason: "waiting for receipt check to finish",
		Actions:    []Action{{Kind: ActionWait, Step: "receipt"}},
	}
	running := []StepRun{{
		ID: "r2", Step: "policy check", Round: 2, Vendor: "auditor",
		Input: c1, State: RunRunning, Started: t0,
	}}
	got := ProjectLines(t1, steps, rerunDec, running, nil)
	if len(got) != 1 || got[0].Status != LineRunning ||
		got[0].Round != 2 || !got[0].Since.Equal(t0) {
		t.Fatalf("rerun with running step = %+v", got)
	}

	// Prerequisite rerun keeps completed verdict & link for same input.
	completed := []StepRun{{
		ID: "r1", Step: "policy check", Round: 1, Vendor: "auditor",
		Input: c1, State: RunCompleted, Verdict: "approved",
		Started: t0, Ended: t0.Add(time.Minute), Link: "https://claims/r1",
	}}
	got = ProjectLines(t1, steps, rerunDec, completed, nil)
	if len(got) != 1 || got[0].Status != LineCompleted ||
		got[0].Verdict != "approved" ||
		got[0].Link != "https://claims/r1" || got[0].Attempts != 1 {
		t.Fatalf("rerun with completed step = %+v", got)
	}

	// Transient outage (HasInput=false, Head="") keeps latest completed
	// verdict or live work (live beats older completed).
	transientDec := Decision{
		HasInput: false, Vendor: "auditor",
		WaitReason: "service 503", WaitDue: t1.Add(time.Minute),
		Actions: []Action{{Kind: ActionWait, Step: "policy check"}},
	}
	multiCompleted := []StepRun{
		{
			ID: "r1", Step: "policy check", Round: 1, Vendor: "auditor",
			Input: c1, State: RunCompleted, Verdict: "rejected",
			Started: t0, Ended: t0.Add(time.Minute), Link: "https://claims/r1",
		},
		{
			ID: "r2", Step: "policy check", Round: 2, Vendor: "auditor",
			Input: c2, State: RunCompleted, Verdict: "approved",
			Started: t0, Ended: t1, Link: "https://claims/r2",
		},
		{
			ID: "r2-newer", Step: "policy check", Round: 2, Vendor: "auditor",
			Input: c2, State: RunCompleted, Verdict: "approved",
			Started: t0, Ended: t1.Add(time.Second), Link: "https://claims/r2b",
		},
	}
	got = ProjectLines(t1, steps, transientDec, multiCompleted, nil)
	if len(got) != 1 || got[0].Status != LineCompleted ||
		got[0].Round != 2 || got[0].Link != "https://claims/r2b" {
		t.Fatalf("transient outage latest completed = %+v", got)
	}

	liveAndOldDone := []StepRun{
		completed[0],
		{
			ID: "r2", Step: "policy check", Round: 2, Vendor: "auditor",
			Input: c2, State: RunRunning, Started: t1,
		},
	}
	got = ProjectLines(t1, steps, transientDec, liveAndOldDone, nil)
	if len(got) != 1 || got[0].Status != LineRunning || got[0].Round != 2 {
		t.Fatalf("transient outage live step = %+v", got)
	}

	// New head known (HasInput=false, Head=h2) hides stale h1 verdict.
	newHeadDec := Decision{
		HasInput: false, Input: Input{Head: "h2"}, Vendor: "auditor",
		WaitReason: "waiting for policy feed",
		WaitDue:    t1.Add(time.Minute),
		Actions:    []Action{{Kind: ActionWait, Step: "policy check"}},
	}
	got = ProjectLines(t1, steps, newHeadDec, completed, nil)
	if len(got) != 1 || got[0].Status != LineWaiting ||
		got[0].Verdict != "" || got[0].Link != "" ||
		got[0].Reason != "waiting for policy feed" {
		t.Fatalf("new head must hide stale h1 verdict = %+v", got)
	}

	// ActionAsk hides stale completed verdict even on same head, while keeping
	// live runs visible.
	askSameHead := Decision{
		HasInput: false, Input: Input{Head: "h1"}, Vendor: "auditor",
		WaitReason: "missing detail",
		Actions:    []Action{{Kind: ActionAsk, Step: "policy check"}},
	}
	got = ProjectLines(t1, steps, askSameHead, completed, nil)
	if len(got) != 1 || got[0].Status != LineBlocked || got[0].Verdict != "" {
		t.Fatalf("ActionAsk must hide completed verdict = %+v", got)
	}
	got = ProjectLines(t1, steps, askSameHead, running, nil)
	if len(got) != 1 || got[0].Status != LineRunning || got[0].Round != 2 {
		t.Fatalf("ActionAsk must keep live run = %+v", got)
	}

	// RunPosting on second judge step stays visible behind prepended first
	// step wait line.
	postingSecond := []StepRun{{
		ID: "s1", Step: "second check", Round: 1, Vendor: "auditor",
		Input: c1, State: RunPosting, Started: t0,
		PostRetryAt: t1.Add(5 * time.Minute),
	}}
	got = ProjectLines(t1, steps, newHeadDec, postingSecond, nil)
	if len(got) != 2 ||
		got[0].Step != "policy check" || got[0].Status != LineWaiting ||
		got[1].Step != "second check" || got[1].Status != LinePosting ||
		!got[1].RetryAt.Equal(t1.Add(5*time.Minute)) {
		t.Fatalf("posting during early wait = %+v", got)
	}
}
