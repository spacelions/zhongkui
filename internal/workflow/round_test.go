package workflow

import (
	"slices"
	"testing"
	"time"
)

func TestExtractReceiptMarkerAndParseManualReview(t *testing.T) {
	marker, ok := ExtractReceiptMarker(
		"**Round 1 review (Gemini)**\nBody\n<!-- zk:review-receipt:run-abc-1 -->\n",
	)
	if !ok || marker != "run-abc-1" {
		t.Fatalf("ExtractReceiptMarker = (%q, %v), want run-abc-1", marker, ok)
	}
	for _, bad := range []string{
		"no receipt here",
		"<!-- zk:review-receipt: -->",
		"<!-- zk:review-receipt:has space -->",
		"<!-- zk:review-receipt:m1 --> trailing text",
	} {
		if m, ok := ExtractReceiptMarker(bad); ok {
			t.Errorf("ExtractReceiptMarker(%q) = %q, want false", bad, m)
		}
	}

	validPrimary := SubmittedReview{
		ID: "r1", ViewerDidAuthor: true, State: "COMMENTED",
		Body: "**Round 3 review (Gemini)**\r\n**Nothing must change**",
		URL:  "https://example/r1",
	}
	m, ok := ParseManualReview(validPrimary)
	if !ok || m.Role != StepReview || m.Round != 3 || m.Reviewer != "Gemini" {
		t.Fatalf("ParseManualReview(primary) = (%+v, %v)", m, ok)
	}

	validSec := SubmittedReview{
		ID: "r2", ViewerDidAuthor: true, State: "APPROVED",
		Body: "**Round 2 security review (Codex)**\nDetails",
	}
	m, ok = ParseManualReview(validSec)
	if !ok || m.Role != StepSecurityReview || m.Round != 2 ||
		m.Reviewer != "Codex" {
		t.Fatalf("ParseManualReview(security) = (%+v, %v)", m, ok)
	}

	invalidRevs := []SubmittedReview{
		{
			ViewerDidAuthor: false, State: "COMMENTED",
			Body: "**Round 1 review (Gemini)**",
		},
		{
			ViewerDidAuthor: true, State: "PENDING",
			Body: "**Round 1 review (Gemini)**",
		},
		{
			ViewerDidAuthor: true, State: "COMMENTED",
			Body: "**Round 0 review (Gemini)**",
		},
		{
			ViewerDidAuthor: true, State: "COMMENTED",
			Body: "**Round 01 review (Gemini)**",
		},
		{
			ViewerDidAuthor: true, State: "COMMENTED",
			Body: "**Round 1 review (   )**",
		},
		{
			ViewerDidAuthor: true, State: "COMMENTED",
			Body: "**Round 1 review (Gem\x00ini)**",
		},
		{
			ViewerDidAuthor: true, State: "COMMENTED",
			Body: "Intro\n**Round 1 review (Gemini)**",
		},
		{
			ViewerDidAuthor: true, State: "COMMENTED",
			Body: "**Round 1 review (Gemini)** extra",
		},
		{
			ViewerDidAuthor: true, State: "COMMENTED",
			Body: "**Tech spec round 1 review (Gemini)**",
		},
	}
	for i, rev := range invalidRevs {
		if got, ok := ParseManualReview(rev); ok {
			t.Errorf("invalidRevs[%d] parsed as %+v, want false", i, got)
		}
	}
}

func TestReconcileRoundsManualReceiptsAndSharedNumbers(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	c1 := Input{HeadSHA: "c1", Criteria: "ac1"}
	c2 := Input{HeadSHA: "c2", Criteria: "ac1"}

	// Lost-reply security post in round 4 reconciled against fresh GitHub
	// reviews, counted once with primary round 4; next commit c2 starts at 5.
	runs := []ReviewRun{
		{
			ID: "r4-primary", Role: StepReview, Round: 4, Input: c1,
			State: RunCompleted, Started: t1, Ended: t1.Add(time.Minute),
			Marker: "m4-p", Link: "https://gh/r4p",
			SecuritySignal: SignalYes, SecurityReason: "auth changed",
		},
		{
			ID: "r4-sec", Role: StepSecurityReview, Round: 4, Input: c1,
			State: RunPosting, Started: t1, Ended: t1.Add(2 * time.Minute),
			Marker: "m4-s",
		},
	}
	reviews := []SubmittedReview{
		{
			ID: "gh1", ViewerDidAuthor: true, State: "COMMENTED",
			CommitOID: "c1", URL: "https://gh/r4p",
			Body: "**Round 4 review (Gemini)**\n<!-- zk:review-receipt:m4-p -->",
		},
		{
			ID: "gh2", ViewerDidAuthor: true, State: "COMMENTED",
			CommitOID: "c1", URL: "https://gh/r4s",
			Body: "**Round 4 security review (Gemini)**\n" +
				"<!-- zk:review-receipt:m4-s -->",
		},
		// Wrong commit OID must not reconcile or hide a manual review.
		{
			ID: "gh-manual-r2", ViewerDidAuthor: true, State: "COMMENTED",
			CommitOID: "c0", URL: "https://gh/m2",
			Body: "**Round 2 review (Gemini)**\nManual round",
		},
		{
			ID: "gh-manual-r2-sec", ViewerDidAuthor: true, State: "COMMENTED",
			CommitOID: "c0", URL: "https://gh/m2s",
			Body: "**Round 2 security review (Gemini)**\nManual sec",
		},
		{
			ID: "gh-manual-r1", ViewerDidAuthor: true, State: "COMMENTED",
			CommitOID: "c0", URL: "https://gh/m1",
			Body: "**Round 1 review (Gemini)**\nEarlier manual",
		},
	}

	planC1 := ReconcileRounds(c1, true, runs, reviews)
	if planC1.PrimaryRound != 4 || planC1.SecurityRound != 4 ||
		planC1.WaitForPrimary || planC1.HighestCounted != 4 ||
		planC1.ReconciledLinks["r4-sec"] != "https://gh/r4s" ||
		planC1.CurrentPrimarySignal != SignalYes ||
		planC1.CurrentPrimaryReason != "auth changed" ||
		!slices.Equal(planC1.ManualRoundsByRole[StepReview], []int{1, 2}) ||
		!slices.Equal(planC1.ManualRoundsByRole[StepSecurityReview], []int{2}) {
		t.Fatalf("planC1 = %+v", planC1)
	}

	// Next commit c2 starts round 5 with primary first (WaitForPrimary=true),
	// and stale c1 primary signal does NOT carry over to c2.
	planC2 := ReconcileRounds(c2, true, runs, reviews)
	if planC2.PrimaryRound != 5 || planC2.SecurityRound != 5 ||
		!planC2.WaitForPrimary || planC2.CurrentPrimarySignal != SignalNone {
		t.Fatalf("planC2 = %+v", planC2)
	}

	// Standalone security review with no primary planned defaults to round 1.
	standalone := ReconcileRounds(c2, false, nil, reviews)
	if standalone.PrimaryRound != 0 || standalone.SecurityRound != 1 ||
		standalone.WaitForPrimary {
		t.Fatalf("standalone = %+v, want SecurityRound=1", standalone)
	}
}

func TestReconcileRoundsProvisionalRetryFailureAndCancellation(t *testing.T) {
	c1 := Input{HeadSHA: "c1", Criteria: "ac"}
	c2 := Input{HeadSHA: "c2", Criteria: "ac"}

	// Failed and cancelled runs on c1 consume NO round for c2.
	failedAndCancelled := []ReviewRun{
		{ID: "f1", Role: StepReview, Round: 1, Input: c1, State: RunFailed},
		{ID: "x1", Role: StepReview, Round: 1, Input: c1, State: RunCancelled},
	}
	plan := ReconcileRounds(c2, true, failedAndCancelled, nil)
	if plan.PrimaryRound != 1 || plan.HighestCounted != 0 || !plan.WaitForPrimary {
		t.Fatalf("after fail+cancel on c1, c2 = %+v, want round 1", plan)
	}

	// Active running primary reserves provisional round for security.
	running := []ReviewRun{
		{ID: "r1", Role: StepReview, Round: 2, Input: c2, State: RunRunning},
	}
	plan = ReconcileRounds(c2, true, running, nil)
	if plan.PrimaryRound != 2 || plan.SecurityRound != 2 || plan.WaitForPrimary {
		t.Fatalf("running provisional = %+v, want round 2", plan)
	}

	// Primary in retry wait keeps its provisional number for security...
	retrying := []ReviewRun{
		{ID: "c1-done", Role: StepReview, Round: 1, Input: c1, State: RunCompleted},
		{ID: "c2-fail", Role: StepReview, Round: 2, Input: c2, State: RunFailed},
	}
	plan = ReconcileRounds(c2, true, retrying, nil)
	if plan.PrimaryRound != 2 || plan.SecurityRound != 2 || plan.WaitForPrimary {
		t.Fatalf("retry provisional = %+v, want round 2", plan)
	}

	// ...unless an intervening completed/manual round already took round 2.
	manualTook2 := []SubmittedReview{{
		ID: "m2", ViewerDidAuthor: true, State: "COMMENTED",
		Body: "**Round 2 review (Gemini)**\nHand re-check",
	}}
	plan = ReconcileRounds(c2, true, retrying, manualTook2)
	if plan.PrimaryRound != 3 || plan.SecurityRound != 3 || plan.WaitForPrimary {
		t.Fatalf("intervening manual round 2 = %+v, want round 3", plan)
	}

	// Security completing first commits the shared round for primary retry.
	secFirst := []ReviewRun{
		{ID: "p-fail", Role: StepReview, Round: 2, Input: c2, State: RunFailed},
		{
			ID: "s-done", Role: StepSecurityReview, Round: 2, Input: c2,
			State: RunCompleted,
		},
	}
	plan = ReconcileRounds(c2, true, secFirst, nil)
	if plan.PrimaryRound != 2 || plan.SecurityRound != 2 ||
		plan.HighestCounted != 2 || plan.WaitForPrimary {
		t.Fatalf("security completed first = %+v, want round 2", plan)
	}

	// Posting receipt on wrong commit OID does NOT reconcile.
	wrongCommit := []ReviewRun{{
		ID: "post-1", Role: StepReview, Round: 2, Input: c2,
		State: RunPosting, Marker: "mk-wrong",
	}}
	wrongCommitRev := []SubmittedReview{{
		ID: "gh-wrong", ViewerDidAuthor: true, State: "COMMENTED",
		CommitOID: "c1", URL: "https://gh/wrong",
		Body: "**Round 2 review (Gemini)**\n<!-- zk:review-receipt:mk-wrong -->",
	}}
	plan = ReconcileRounds(c2, true, wrongCommit, wrongCommitRev)
	if len(plan.ReconciledLinks) != 0 {
		t.Fatalf("wrong commit reconciled: %+v", plan.ReconciledLinks)
	}
}

func TestReconcileRoundsOpenFindingsAndManualBoundary(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	c1 := Input{HeadSHA: "c1", Criteria: "ac"}
	c2 := Input{HeadSHA: "c2", Criteria: "ac"}
	c3 := Input{HeadSHA: "c3", Criteria: "ac"}

	runs := []ReviewRun{
		// Security round 1 opens items 1 and 2.
		{
			ID: "s1", Role: StepSecurityReview, Round: 1, Input: c1,
			State: RunCompleted, Started: t1, Ended: t1.Add(time.Minute),
			MustChange: []FindingItem{
				{Number: 1, Title: "Missing token check"},
				{Number: 2, Title: "Path traversal"},
			},
		},
		// Failed security round 2 must NOT settle anything.
		{
			ID: "s2-fail", Role: StepSecurityReview, Round: 2, Input: c2,
			State: RunFailed,
			Earlier: []FindingSettlement{
				{Round: 1, Number: 1, Settled: true, Why: "ignored"},
			},
		},
		// Security round 2 settles (1,1), keeps (1,2) open, and reports an
		// unsettled item from a manual round (0-not-used -> round 1 #9).
		{
			ID: "s2", Role: StepSecurityReview, Round: 2, Input: c2,
			State: RunCompleted, Started: t1.Add(2 * time.Minute),
			Ended: t1.Add(3 * time.Minute),
			Earlier: []FindingSettlement{
				{Round: 1, Number: 1, Settled: true, Why: "fixed"},
				{Round: 1, Number: 2, Settled: false, Why: "still vulnerable"},
				{Round: 1, Number: 9, Settled: false, Why: "manual item open"},
			},
		},
	}
	// Manual security round 3 heading MUST NOT close findings or set signals.
	manualReviews := []SubmittedReview{{
		ID: "m3", ViewerDidAuthor: true, State: "COMMENTED",
		Body: "**Round 3 security review (Gemini)**\n**Nothing must change**",
	}}

	plan := ReconcileRounds(c3, true, runs, manualReviews)
	wantOpen := []OpenFinding{
		{Role: StepSecurityReview, Round: 1, Number: 2, Title: "Path traversal"},
		{Role: StepSecurityReview, Round: 1, Number: 9, Title: "manual item open"},
	}
	if !slices.Equal(plan.OpenFindings[StepSecurityReview], wantOpen) {
		t.Fatalf("OpenFindings = %+v, want %+v",
			plan.OpenFindings[StepSecurityReview], wantOpen)
	}
	if plan.HighestCounted != 3 || plan.PrimaryRound != 4 {
		t.Fatalf("manual round 3 should advance next round to 4: %+v", plan)
	}
	if plan.CurrentPrimarySignal != SignalNone {
		t.Fatalf("manual review must not set primary security signal: %q",
			plan.CurrentPrimarySignal)
	}
}
