package workflow

import (
	"testing"
	"time"
)

func TestProjectLinesLegacySkippedEndedAndStopping(t *testing.T) {
	now := time.Date(2026, 12, 27, 11, 52, 0, 0, time.UTC)

	// Legacy row suppresses all review lines.
	if got := ProjectLines(now, PRDecision{Legacy: true}, nil, nil); got != nil {
		t.Fatalf("legacy lines = %+v, want nil", got)
	}
	// Opt-out / docs-only skipped row suppresses all review lines.
	if got := ProjectLines(now, PRDecision{Skipped: true}, nil, nil); got != nil {
		t.Fatalf("skipped lines = %+v, want nil", got)
	}
	// Ended PR with no running runs produces no lines.
	if got := ProjectLines(now, PRDecision{Ended: true}, nil, nil); got != nil {
		t.Fatalf("ended idle lines = %+v, want nil", got)
	}
	// Stopping runs still show live running line until exited.
	runs := []ReviewRun{
		{
			ID: "r1", Role: StepReview, Round: 2, Vendor: "gemini",
			Input: Input{HeadSHA: "c1", Criteria: "ac"}, State: RunRunning,
			Started: now.Add(-time.Minute),
		},
		{
			ID: "r0", Role: StepReview, Round: 1,
			Input: Input{HeadSHA: "c0", Criteria: "ac"}, State: RunCompleted,
		},
	}
	stopDec := PRDecision{
		WaitReason: "head commit changed",
		Actions:    []Action{{Kind: ActionStop, Step: StepReview, RunID: "r1"}},
	}
	got := ProjectLines(now, stopDec, runs, nil)
	if len(got) != 1 || got[0].Status != LineRunning ||
		got[0].Reason != "head commit changed" ||
		!got[0].Since.Equal(now.Add(-time.Minute)) {
		t.Fatalf("stopping lines = %+v", got)
	}
}

func TestProjectLinesWaitTimestampPreservationAndStaleHiding(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 11, 50, 0, 0, time.UTC)
	t2 := t1.Add(3 * time.Minute)
	c1 := Input{HeadSHA: "c1", Criteria: "ac1"}
	c2 := Input{HeadSHA: "c2", Criteria: "ac1"}

	// Pre-step blocked/ask and wait lines.
	if got := ProjectLines(t1, PRDecision{}, nil, nil); got != nil {
		t.Fatalf("empty pre-step = %+v, want nil", got)
	}
	askDec := PRDecision{
		Vendor: "gemini", WaitReason: "criteria missing",
		Actions: []Action{{Kind: ActionAsk, Step: StepReview}},
	}
	askLines := ProjectLines(t1, askDec, nil, nil)
	if len(askLines) != 1 || askLines[0].Status != LineBlocked ||
		!askLines[0].Since.Equal(t1) {
		t.Fatalf("askLines = %+v", askLines)
	}

	// Same input + same reason at t2 preserves t1 wait timestamp.
	ciWaitDec := PRDecision{
		HasInput: true, Input: c1, Vendor: "gemini",
		WaitReason: "waiting for Lint",
		Actions:    []Action{{Kind: ActionWait, Step: StepCI}},
	}
	wait1 := ProjectLines(t1, ciWaitDec, nil, nil)
	wait2 := ProjectLines(t2, ciWaitDec, nil, wait1)
	if len(wait2) != 1 || wait2[0].Status != LineWaiting ||
		!wait2[0].Since.Equal(t1) || wait2[0].Since.Location() != time.UTC {
		t.Fatalf("preserved wait = %+v, want UTC Since=%v", wait2, t1)
	}

	// Reason changes on same input -> new timestamp t2.
	ciWaitOther := ciWaitDec
	ciWaitOther.WaitReason = "waiting for Tests"
	wait3 := ProjectLines(t2, ciWaitOther, nil, wait1)
	if !wait3[0].Since.Equal(t2) {
		t.Fatalf("changed reason Since = %v, want %v", wait3[0].Since, t2)
	}

	// Completed verdict on c1 is hidden immediately when input changes to c2.
	completedC1 := []ReviewRun{{
		ID: "r1", Role: StepReview, Round: 1, Vendor: "gemini",
		Input: c1, State: RunCompleted, Verdict: "nothing must change",
		Started: t1, Ended: t1.Add(time.Minute), FindingCount: 0,
		Link: "https://gh/r1",
	}}
	readyC1 := PRDecision{
		HasInput: true, Input: c1, Vendor: "gemini", Path: PathFull,
		Rounds: RoundPlan{PrimaryRound: 1, SecurityRound: 1},
		Actions: []Action{
			{Kind: ActionDone, Step: StepCI},
			{Kind: ActionDone, Step: StepReview},
			{Kind: ActionDone, Step: StepSecurityReview},
		},
	}
	doneLines := ProjectLines(t1.Add(2*time.Minute), readyC1, completedC1, nil)
	if len(doneLines) != 1 || doneLines[0].Status != LineCompleted ||
		doneLines[0].Verdict != "nothing must change" ||
		doneLines[0].Link != "https://gh/r1" {
		t.Fatalf("completed c1 lines = %+v", doneLines)
	}

	// Now input changes to c2 -> old verdict disappears immediately.
	readyC2 := PRDecision{
		HasInput: true, Input: c2, Vendor: "gemini", Path: PathFull,
		Rounds: RoundPlan{PrimaryRound: 2, SecurityRound: 2},
		Actions: []Action{
			{Kind: ActionDone, Step: StepCI},
			{Kind: ActionStart, Step: StepReview},
			{Kind: ActionWait, Step: StepSecurityReview, Reason: "waiting for review"},
		},
	}
	c2Lines := ProjectLines(t2, readyC2, completedC1, doneLines)
	if len(c2Lines) != 1 || c2Lines[0].Status != LineWaiting ||
		c2Lines[0].Verdict != "" || c2Lines[0].Link != "" ||
		c2Lines[0].Reason != "waiting for a place" ||
		c2Lines[0].Round != 2 || !c2Lines[0].Since.Equal(t2) {
		t.Fatalf("stale verdict must hide on c2: %+v", c2Lines)
	}
}

func TestProjectLinesRunningPostingRetryAndExhausted(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 11, 52, 0, 0, time.UTC)
	c1 := Input{HeadSHA: "c1", Criteria: "ac1"}

	// Running + posting + reconciled link + failed retry + exhausted + ask.
	dec := PRDecision{
		HasInput: true, Input: c1, Vendor: "gemini", Path: PathFull,
		Rounds: RoundPlan{PrimaryRound: 2, SecurityRound: 2},
		Actions: []Action{
			{Kind: ActionDone, Step: StepCI},
			{Kind: ActionWait, Step: StepReview},
			{Kind: ActionWait, Step: StepSecurityReview},
		},
	}
	runningAndPosting := []ReviewRun{
		{
			ID: "r1", Role: StepReview, Round: 2, Vendor: "gemini",
			Input: c1, State: RunRunning, Started: t0,
		},
		{
			ID: "s1", Role: StepSecurityReview, Round: 2, Vendor: "gemini",
			Input: c1, State: RunPosting, Started: t0,
			PostRetryAt: t0.Add(5 * time.Minute),
		},
	}
	got := ProjectLines(t0.Add(time.Minute), dec, runningAndPosting, nil)
	if len(got) != 2 ||
		got[0].Status != LineRunning || !got[0].Since.Equal(t0) ||
		got[1].Status != LinePosting || got[1].Reason != "posting review" ||
		!got[1].Since.Equal(t0) ||
		!got[1].RetryAt.Equal(t0.Add(5*time.Minute)) {
		t.Fatalf("running+posting = %+v", got)
	}

	// Exhausted failures on review (3) and retry wait on security (1).
	retryDue := t0.Add(6 * time.Minute)
	failRuns := []ReviewRun{
		{
			ID: "f1", Role: StepReview, Round: 2, Input: c1,
			State: RunFailed, Ended: t0,
		},
		{
			ID: "f2", Role: StepReview, Round: 2, Input: c1,
			State: RunFailed, Ended: t0,
		},
		{
			ID: "f3", Role: StepReview, Round: 2, Input: c1, State: RunFailed,
			Ended: t0.Add(time.Minute), Reason: "invalid form",
		},
		{
			ID: "sf1", Role: StepSecurityReview, Round: 2, Input: c1,
			State: RunFailed, Ended: t0.Add(time.Minute), Reason: "timeout",
		},
	}
	failDec := dec
	failDec.Actions = []Action{
		{Kind: ActionDone, Step: StepCI},
		{Kind: ActionDone, Step: StepReview, Reason: "exhausted"},
		{
			Kind: ActionWait, Step: StepSecurityReview,
			Reason: "waiting to retry after failed attempt 1", Due: retryDue,
		},
	}
	got = ProjectLines(t0.Add(2*time.Minute), failDec, failRuns, nil)
	if len(got) != 2 ||
		got[0].Status != LineFailed || got[0].Attempts != 3 ||
		got[0].Reason != "invalid form" ||
		got[1].Status != LineWaiting || got[1].Attempts != 1 ||
		!got[1].RetryAt.Equal(retryDue) {
		t.Fatalf("exhausted+retry = %+v", got)
	}

	// Pending ActionAsk in step map maps to LineBlocked.
	askStepDec := dec
	askStepDec.Actions = []Action{
		{Kind: ActionAsk, Step: StepReview, Reason: "needs clarification"},
	}
	got = ProjectLines(t0, askStepDec, nil, nil)
	if len(got) != 1 || got[0].Status != LineBlocked {
		t.Fatalf("ask step line = %+v", got)
	}
}

func TestProjectLinesPreStepKeepsLiveAndCurrentRuns(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 11, 52, 0, 0, time.UTC)
	t1 := t0.Add(2 * time.Minute)
	c1 := Input{HeadSHA: "c1", Criteria: "ac1"}
	c2 := Input{HeadSHA: "c2", Criteria: "ac1"}

	// Required check rerunning (HasInput=true, Path="") keeps live running
	// review with its round and start time.
	rerunDec := PRDecision{
		HasInput: true, Input: c1, Vendor: "gemini",
		WaitReason: "waiting for required check \"Lint\" to finish",
		Actions:    []Action{{Kind: ActionWait, Step: StepCI}},
	}
	running := []ReviewRun{{
		ID: "r2", Role: StepReview, Round: 2, Vendor: "gemini",
		Input: c1, State: RunRunning, Started: t0,
	}}
	got := ProjectLines(t1, rerunDec, running, nil)
	if len(got) != 1 || got[0].Status != LineRunning ||
		got[0].Round != 2 || !got[0].Since.Equal(t0) {
		t.Fatalf("rerun with running review = %+v", got)
	}

	// Required check rerunning keeps completed verdict & link for same input.
	completed := []ReviewRun{{
		ID: "r1", Role: StepReview, Round: 1, Vendor: "gemini",
		Input: c1, State: RunCompleted, Verdict: "nothing must change",
		Started: t0, Ended: t0.Add(time.Minute), Link: "https://gh/r1",
	}}
	got = ProjectLines(t1, rerunDec, completed, nil)
	if len(got) != 1 || got[0].Status != LineCompleted ||
		got[0].Verdict != "nothing must change" ||
		got[0].Link != "https://gh/r1" || got[0].Attempts != 1 {
		t.Fatalf("rerun with completed review = %+v", got)
	}

	// Transient GitHub/Linear failure (HasInput=false, HeadSHA="") keeps
	// latest completed verdict or live running work (live beats old done).
	transientDec := PRDecision{
		HasInput: false, Vendor: "gemini",
		WaitReason: "GitHub 503", WaitDue: t1.Add(time.Minute),
		Actions: []Action{{Kind: ActionWait, Step: StepReview}},
	}
	multiCompleted := []ReviewRun{
		{
			ID: "r1", Role: StepReview, Round: 1, Vendor: "gemini",
			Input: c1, State: RunCompleted, Verdict: "changes needed",
			Started: t0, Ended: t0.Add(time.Minute), Link: "https://gh/r1",
		},
		{
			ID: "r2", Role: StepReview, Round: 2, Vendor: "gemini",
			Input: c2, State: RunCompleted, Verdict: "nothing must change",
			Started: t0, Ended: t1, Link: "https://gh/r2",
		},
		{
			ID: "r2-newer", Role: StepReview, Round: 2, Vendor: "gemini",
			Input: c2, State: RunCompleted, Verdict: "nothing must change",
			Started: t0, Ended: t1.Add(time.Second), Link: "https://gh/r2b",
		},
	}
	got = ProjectLines(t1, transientDec, multiCompleted, nil)
	if len(got) != 1 || got[0].Status != LineCompleted ||
		got[0].Round != 2 || got[0].Link != "https://gh/r2b" {
		t.Fatalf("transient outage latest completed = %+v", got)
	}

	liveAndOldDone := []ReviewRun{
		completed[0],
		{
			ID: "r2", Role: StepReview, Round: 2, Vendor: "gemini",
			Input: c2, State: RunRunning, Started: t1,
		},
	}
	got = ProjectLines(t1, transientDec, liveAndOldDone, nil)
	if len(got) != 1 || got[0].Status != LineRunning || got[0].Round != 2 {
		t.Fatalf("transient outage live review = %+v", got)
	}

	// New commit known (HasInput=false, HeadSHA=c2) hides stale c1 verdict
	// and shows the pre-step blocked/waiting line instead.
	newHeadDec := PRDecision{
		HasInput: false, Input: Input{HeadSHA: "c2"}, Vendor: "gemini",
		WaitReason: "waiting for current Linear poll",
		WaitDue:    t1.Add(time.Minute),
		Actions:    []Action{{Kind: ActionWait, Step: StepReview}},
	}
	got = ProjectLines(t1, newHeadDec, completed, nil)
	if len(got) != 1 || got[0].Status != LineWaiting ||
		got[0].Verdict != "" || got[0].Link != "" ||
		got[0].Reason != "waiting for current Linear poll" {
		t.Fatalf("new head must hide stale c1 verdict = %+v", got)
	}

	// RunPosting during early wait stays visible (even on security role
	// while primary shows pre-step wait line first).
	postingSec := []ReviewRun{{
		ID: "s1", Role: StepSecurityReview, Round: 1, Vendor: "gemini",
		Input: c1, State: RunPosting, Started: t0,
		PostRetryAt: t1.Add(5 * time.Minute),
	}}
	got = ProjectLines(t1, newHeadDec, postingSec, nil)
	if len(got) != 2 ||
		got[0].Role != StepReview || got[0].Status != LineWaiting ||
		got[1].Role != StepSecurityReview || got[1].Status != LinePosting ||
		!got[1].RetryAt.Equal(t1.Add(5*time.Minute)) {
		t.Fatalf("posting during early wait = %+v", got)
	}
}

func TestDecidePRToProjectLinesEarlyExitsAndAsk(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	t1 := t0.Add(2 * time.Minute)
	f := basePRFacts()
	c1 := Input{
		HeadSHA:  f.HeadSHA,
		Criteria: "## Acceptance criteria\n\n- **AC1:** works.",
	}
	c2SHA := "cccccccccccccccccccccccccccccccccccccccc"
	completedC1 := []ReviewRun{{
		ID: "r1", Role: StepReview, Round: 1, Vendor: "gemini",
		Input: c1, State: RunCompleted, Verdict: "nothing must change",
		Started: t0, Ended: t0.Add(time.Minute), Link: "https://gh/r1",
	}}

	// 1. Old c1 completed + new head c2 with failed GitHub look -> hides c1.
	ghFailC2 := f
	ghFailC2.HeadSHA = c2SHA
	ghFailC2.GitHubLook = LookHealth{
		Current: false, Failure: "GitHub 503", Until: t1.Add(time.Minute),
	}
	ghFailC2.Runs = completedC1
	dec := DecidePR(t1, ghFailC2)
	got := ProjectLines(t1, dec, ghFailC2.Runs, nil)
	if len(got) != 1 || got[0].Status != LineWaiting ||
		got[0].Verdict != "" || got[0].Reason != "GitHub 503" {
		t.Fatalf("failed GitHub on c2 = %+v (dec=%+v)", got, dec)
	}

	// 2. Old c1 completed + new head c2 with broken settings -> hides c1.
	badCfgC2 := f
	badCfgC2.HeadSHA = c2SHA
	badCfgC2.Settings = Fact[string]{
		Presence: Unavailable, Reason: "settings unreadable",
	}
	badCfgC2.Runs = completedC1
	dec = DecidePR(t1, badCfgC2)
	got = ProjectLines(t1, dec, badCfgC2.Runs, nil)
	if len(got) != 1 || got[0].Status != LineBlocked ||
		got[0].Verdict != "" || got[0].Reason != "settings unreadable" {
		t.Fatalf("broken settings on c2 = %+v", got)
	}

	// 3. Old c1 completed + same head c1 with removed criteria (FactsAsk)
	// -> hides c1 verdict and shows blocked question to the maintainer.
	askC1 := f
	askC1.Issue.Description = "## Summary\nCriteria removed."
	askC1.Runs = completedC1
	dec = DecidePR(t1, askC1)
	got = ProjectLines(t1, dec, askC1.Runs, nil)
	if len(got) != 1 || got[0].Status != LineBlocked ||
		got[0].Verdict != "" || got[0].Link != "" {
		t.Fatalf("FactsAsk must hide stale c1 verdict = %+v", got)
	}

	// 4. Old c1 completed + same head c1 with transient GitHub failure ->
	// keeps c1 verdict & link visible.
	ghFailC1 := f
	ghFailC1.GitHubLook = LookHealth{
		Current: false, Failure: "GitHub 503", Until: t1.Add(time.Minute),
	}
	ghFailC1.Runs = completedC1
	dec = DecidePR(t1, ghFailC1)
	got = ProjectLines(t1, dec, ghFailC1.Runs, nil)
	if len(got) != 1 || got[0].Status != LineCompleted ||
		got[0].Verdict != "nothing must change" ||
		got[0].Link != "https://gh/r1" {
		t.Fatalf("transient GitHub on c1 must keep verdict = %+v", got)
	}

	// 5. Live RunRunning + FactsAsk -> keeps live running line visible.
	liveAsk := askC1
	liveAsk.Runs = []ReviewRun{{
		ID: "r2", Role: StepReview, Round: 2, Vendor: "gemini",
		Input: c1, State: RunRunning, Started: t0,
	}}
	dec = DecidePR(t1, liveAsk)
	got = ProjectLines(t1, dec, liveAsk.Runs, nil)
	if len(got) != 1 || got[0].Status != LineRunning || got[0].Round != 2 {
		t.Fatalf("live running + FactsAsk = %+v", got)
	}

	// 6. confirmedStaleStops during Linear outage -> HasInput is false.
	staleLinearDown := f
	staleLinearDown.HeadSHA = c2SHA
	staleLinearDown.LinearLook = LookHealth{Current: false, Failure: "502"}
	staleLinearDown.Runs = []ReviewRun{{
		ID: "r2", Role: StepReview, Round: 2, Vendor: "gemini",
		Input: c1, State: RunRunning, Started: t0,
	}}
	dec = DecidePR(t1, staleLinearDown)
	if dec.HasInput || len(dec.Actions) != 1 ||
		dec.Actions[0].Kind != ActionStop {
		t.Fatalf("confirmedStaleStops during Linear outage = %+v", dec)
	}
}
