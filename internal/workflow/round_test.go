package workflow

import (
	"slices"
	"testing"
	"time"
)

func TestExtractReceiptMarkerAndParseManualHeading(t *testing.T) {
	const prefix = "<!-- claim-receipt:"
	if got := ExtractReceiptMarker(
		prefix, "**Round 1 policy check (Alice)**\n<!-- claim-receipt:run-1 -->\n",
	); got != "run-1" {
		t.Fatalf("ExtractReceiptMarker = %q, want run-1", got)
	}
	for _, tc := range []struct{ pfx, body string }{
		{"", "<!-- claim-receipt:run-1 -->"},
		{prefix, "no receipt here"},
		{prefix, "<!-- claim-receipt: -->"},
		{prefix, "<!-- claim-receipt:has space -->"},
		{prefix, "<!-- claim-receipt:m1 --> trailing text"},
		{prefix, "<!-- other:m1 -->"},
	} {
		if m := ExtractReceiptMarker(tc.pfx, tc.body); m != "" {
			t.Errorf("ExtractReceiptMarker(%q, %q) = %q, want empty",
				tc.pfx, tc.body, m)
		}
	}

	// Longest step name matches first ("policy (strict)" before "policy",
	// and "policy check" before "policy").
	names := []string{
		"", "policy", "policy (strict)", "policy check", "second check",
	}
	h, ok := ParseManualHeading(
		names, "**Round 3 policy check (Alice)**\r\nDetails",
	)
	if !ok || h.Step != "policy check" || h.Round != 3 || h.Author != "Alice" {
		t.Fatalf("ParseManualHeading(policy check) = (%+v, %v)", h, ok)
	}
	h, ok = ParseManualHeading(
		names, "**Round 1 policy (strict) (Alice)**\nDetails",
	)
	if !ok || h.Step != "policy (strict)" || h.Round != 1 || h.Author != "Alice" {
		t.Fatalf("ParseManualHeading(policy (strict)) = (%+v, %v)", h, ok)
	}
	h, ok = ParseManualHeading(names, "**Round 2 policy (Bob)**\nDetails")
	if !ok || h.Step != "policy" || h.Round != 2 || h.Author != "Bob" {
		t.Fatalf("ParseManualHeading(policy) = (%+v, %v)", h, ok)
	}
	h, ok = ParseManualHeading(
		names, "**Round 4 second check (Carol)**\nDetails",
	)
	if !ok || h.Step != "second check" || h.Round != 4 || h.Author != "Carol" {
		t.Fatalf("ParseManualHeading(second check) = (%+v, %v)", h, ok)
	}

	for _, bad := range []string{
		"Plain intro\n**Round 1 policy check (Alice)**",
		"**Round 1 policy check (Alice)** extra",
		"**Round 0 policy check (Alice)**",
		"**Round 01 policy check (Alice)**",
		"**Round 1a policy check (Alice)**",
		"**Round 1 policy check (   )**",
		"**Round 1 policy check (Ali(ce))**",
		"**Round 1 policy check (Ali\x00ce)**",
		"**Round 1 unknown step (Alice)**",
		"**Round 1**",
	} {
		if got, ok := ParseManualHeading(names, bad); ok {
			t.Errorf("ParseManualHeading(%q) = %+v, want false", bad, got)
		}
	}
}

func TestReconcileRoundsExpenseClaimMultiRound(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	steps := expenseSteps()
	const prefix = "<!-- claim-receipt:"
	c1 := Input{Head: "claim-17", Detail: "$1840"}
	c2 := Input{Head: "claim-17", Detail: "$1480"}

	// Lost-reply second check in round 4 reconciled by marker, counted once
	// with policy check round 4; corrected claim c2 starts at round 5.
	runs := []StepRun{
		{
			ID: "r4-policy", Step: "policy check", Round: 4, Input: c1,
			State: RunCompleted, Started: t1, Ended: t1.Add(time.Minute),
			Marker: "m4-p", Link: "https://claims/r4p",
			Signal: SignalYes, SignalReason: "amount over $1,000",
		},
		{
			ID: "r4-second", Step: "second check", Round: 4, Input: c1,
			State: RunPosting, Started: t1, Ended: t1.Add(2 * time.Minute),
			Marker: "m4-s",
		},
	}
	replies := []SubmittedReply{
		{
			AuthorOwned: true, Active: true, TargetHead: "claim-17",
			Link: "https://claims/r4p",
			Body: "**Round 4 policy check (Alice)**\n<!-- claim-receipt:m4-p -->",
		},
		{
			AuthorOwned: true, Active: true, TargetHead: "claim-17",
			Link: "https://claims/r4s",
			Body: "**Round 4 second check (Bob)**\n<!-- claim-receipt:m4-s -->",
		},
		// Manual headings on earlier rounds (active, author-owned).
		{
			AuthorOwned: true, Active: true, TargetHead: "claim-16",
			Link: "https://claims/m2",
			Body: "**Round 2 policy check (Alice)**\nManual check",
		},
		{
			AuthorOwned: true, Active: true, TargetHead: "claim-16",
			Link: "https://claims/m2s",
			Body: "**Round 2 second check (Bob)**\nManual second check",
		},
		{
			AuthorOwned: true, Active: true, TargetHead: "claim-16",
			Link: "https://claims/m1",
			Body: "**Round 1 policy check (Alice)**\nEarlier manual",
		},
		// Non-author, inactive, and non-heading replies are ignored.
		{
			AuthorOwned: false, Active: true, TargetHead: "claim-16",
			Body: "**Round 9 policy check (Other)**\nIgnored",
		},
		{
			AuthorOwned: true, Active: false, TargetHead: "claim-16",
			Body: "**Round 8 policy check (Alice)**\nDraft",
		},
		{
			AuthorOwned: true, Active: true, TargetHead: "claim-16",
			Body: "Just a comment without heading",
		},
	}

	planC1 := ReconcileRounds(steps, c1, prefix, true, runs, replies)
	if planC1.NextRound["policy check"] != 4 ||
		planC1.NextRound["second check"] != 4 ||
		planC1.WaitForFirst || planC1.HighestCounted != 4 ||
		planC1.ReconciledLinks["r4-second"] != "https://claims/r4s" ||
		planC1.Signals["policy check"] != (SignalAnswer{
			Signal: SignalYes, Reason: "amount over $1,000",
		}) ||
		!slices.Equal(planC1.ManualRounds["policy check"], []int{1, 2}) ||
		!slices.Equal(planC1.ManualRounds["second check"], []int{2}) {
		t.Fatalf("planC1 = %+v", planC1)
	}

	// Next input c2 starts round 5 with first step leading, and c1's signal
	// does NOT carry over to c2.
	planC2 := ReconcileRounds(steps, c2, prefix, true, runs, replies)
	if planC2.NextRound["policy check"] != 5 ||
		planC2.NextRound["second check"] != 5 ||
		!planC2.WaitForFirst || len(planC2.Signals) != 0 {
		t.Fatalf("planC2 = %+v", planC2)
	}

	// countExisting=false defaults fresh assignment to round 1.
	standalone := ReconcileRounds(steps, c2, prefix, false, nil, replies)
	if standalone.NextRound["second check"] != 1 || standalone.WaitForFirst {
		t.Fatalf("standalone = %+v, want round 1", standalone)
	}

	// Steps with no judge steps return empty maps cleanly.
	noJudge := ReconcileRounds(
		[]Step{{Name: "receipt", Kind: StepCheck}}, c1, prefix, true, nil, nil,
	)
	if len(noJudge.NextRound) != 0 || noJudge.WaitForFirst {
		t.Fatalf("noJudge = %+v", noJudge)
	}
}

func TestReconcileRoundsProvisionalRetryFailureAndCancellation(t *testing.T) {
	steps := expenseSteps()
	const prefix = "<!-- claim-receipt:"
	c1 := Input{Head: "c1", Detail: "d"}
	c2 := Input{Head: "c2", Detail: "d"}

	// Failed and cancelled runs on c1 consume NO round for c2.
	failedAndCancelled := []StepRun{
		{ID: "f1", Step: "policy check", Round: 1, Input: c1, State: RunFailed},
		{ID: "x1", Step: "policy check", Round: 1, Input: c1, State: RunCancelled},
	}
	plan := ReconcileRounds(steps, c2, prefix, true, failedAndCancelled, nil)
	if plan.NextRound["policy check"] != 1 || plan.HighestCounted != 0 ||
		!plan.WaitForFirst {
		t.Fatalf("after fail+cancel on c1, c2 = %+v, want round 1", plan)
	}

	// Active running first step reserves provisional round for companion.
	running := []StepRun{{
		ID: "r1", Step: "policy check", Round: 2, Input: c2, State: RunRunning,
	}}
	plan = ReconcileRounds(steps, c2, prefix, true, running, nil)
	if plan.NextRound["policy check"] != 2 ||
		plan.NextRound["second check"] != 2 || plan.WaitForFirst {
		t.Fatalf("running provisional = %+v, want round 2", plan)
	}

	// Step in retry wait keeps its provisional round for companion...
	retrying := []StepRun{
		{
			ID: "c1-done", Step: "policy check", Round: 1, Input: c1,
			State: RunCompleted,
		},
		{
			ID: "c2-fail", Step: "policy check", Round: 2, Input: c2,
			State: RunFailed,
		},
	}
	plan = ReconcileRounds(steps, c2, prefix, true, retrying, nil)
	if plan.NextRound["policy check"] != 2 ||
		plan.NextRound["second check"] != 2 || plan.WaitForFirst {
		t.Fatalf("retry provisional = %+v, want round 2", plan)
	}

	// ...unless an intervening manual round already took round 2.
	manualTook2 := []SubmittedReply{{
		AuthorOwned: true, Active: true,
		Body: "**Round 2 policy check (Alice)**\nHand re-check",
	}}
	plan = ReconcileRounds(steps, c2, prefix, true, retrying, manualTook2)
	if plan.NextRound["policy check"] != 3 ||
		plan.NextRound["second check"] != 3 || plan.WaitForFirst {
		t.Fatalf("intervening manual round 2 = %+v, want round 3", plan)
	}

	// Companion completing first commits shared round for first step's retry.
	secondFirst := []StepRun{
		{ID: "p-fail", Step: "policy check", Round: 2, Input: c2, State: RunFailed},
		{
			ID: "s-done", Step: "second check", Round: 2, Input: c2,
			State: RunCompleted,
		},
	}
	plan = ReconcileRounds(steps, c2, prefix, true, secondFirst, nil)
	if plan.NextRound["policy check"] != 2 ||
		plan.NextRound["second check"] != 2 ||
		plan.HighestCounted != 2 || plan.WaitForFirst {
		t.Fatalf("companion completed first = %+v, want round 2", plan)
	}

	// Posting receipt with wrong TargetHead does NOT reconcile.
	wrongHead := []StepRun{{
		ID: "post-1", Step: "policy check", Round: 2, Input: c2,
		State: RunPosting, Marker: "mk-wrong",
	}}
	wrongHeadReply := []SubmittedReply{{
		AuthorOwned: true, Active: true, TargetHead: "c1",
		Link: "https://claims/wrong",
		Body: "**Round 2 policy check (Alice)**\n<!-- claim-receipt:mk-wrong -->",
	}}
	plan = ReconcileRounds(steps, c2, prefix, true, wrongHead, wrongHeadReply)
	if len(plan.ReconciledLinks) != 0 {
		t.Fatalf("wrong head reconciled: %+v", plan.ReconciledLinks)
	}
}

func TestReconcileRoundsOpenFindingsAndManualBoundary(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	steps := expenseSteps()
	const prefix = "<!-- claim-receipt:"
	c1 := Input{Head: "c1", Detail: "d"}
	c2 := Input{Head: "c2", Detail: "d"}
	c3 := Input{Head: "c3", Detail: "d"}

	runs := []StepRun{
		{
			ID: "s1", Step: "second check", Round: 1, Input: c1,
			State: RunCompleted, Started: t1, Ended: t1.Add(time.Minute),
			MustChange: []FindingItem{
				{Number: 1, Title: "Missing receipt date"},
				{Number: 2, Title: "Tax line unclear"},
			},
		},
		{
			ID: "s2-fail", Step: "second check", Round: 2, Input: c2,
			State: RunFailed,
			Earlier: []FindingSettlement{
				{Round: 1, Number: 1, Settled: true, Why: "ignored"},
			},
		},
		{
			ID: "s2", Step: "second check", Round: 2, Input: c2,
			State: RunCompleted, Started: t1.Add(2 * time.Minute),
			Ended: t1.Add(3 * time.Minute),
			Earlier: []FindingSettlement{
				{Round: 1, Number: 1, Settled: true, Why: "fixed"},
				{Round: 1, Number: 2, Settled: false, Why: "still unclear"},
				{Round: 1, Number: 9, Settled: false, Why: "manual item open"},
			},
		},
	}
	manualReplies := []SubmittedReply{{
		AuthorOwned: true, Active: true,
		Body: "**Round 3 second check (Bob)**\n**Nothing must change**",
	}}

	plan := ReconcileRounds(steps, c3, prefix, true, runs, manualReplies)
	wantOpen := []ItemRef{{Round: 1, Number: 2}, {Round: 1, Number: 9}}
	if !slices.Equal(plan.OpenFindings["second check"], wantOpen) {
		t.Fatalf("OpenFindings = %+v, want %+v",
			plan.OpenFindings["second check"], wantOpen)
	}
	if plan.HighestCounted != 3 || plan.NextRound["policy check"] != 4 {
		t.Fatalf("manual round 3 should advance next round to 4: %+v", plan)
	}
	if len(plan.Signals) != 0 {
		t.Fatalf("manual reply must not set signals: %+v", plan.Signals)
	}
}
