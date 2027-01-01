package pullrequest

import (
	"slices"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"

	"github.com/spacelions/zhongkui/internal/check/form"
)

func TestExtractReceiptMarkerAndParseManualHeading(t *testing.T) {
	body := "**Round 1 review (Gemini)**\n" +
		form.ReceiptMarkerPrefix + "run-abc-1 -->\n"
	if got := ExtractReceiptMarker(body); got != "run-abc-1" {
		t.Fatalf("ExtractReceiptMarker = %q, want run-abc-1", got)
	}
	for _, bad := range []string{
		"no receipt here",
		form.ReceiptMarkerPrefix + " -->",
		form.ReceiptMarkerPrefix + "has space -->",
		form.ReceiptMarkerPrefix + "m1 --> trailing text",
		"<!-- other:m1 -->",
	} {
		if m := ExtractReceiptMarker(bad); m != "" {
			t.Errorf("ExtractReceiptMarker(%q) = %q, want empty", bad, m)
		}
	}

	h, ok := ParseManualHeading(
		"**Round 3 review (Gemini)**\r\n**Nothing must change**",
	)
	if !ok || h.Role != StepReview || h.Round != 3 || h.Reviewer != "Gemini" {
		t.Fatalf("ParseManualHeading(primary) = (%+v, %v)", h, ok)
	}
	h, ok = ParseManualHeading(
		"**Round 2 security review (Codex)**\nDetails",
	)
	if !ok || h.Role != StepSecurityReview || h.Round != 2 ||
		h.Reviewer != "Codex" {
		t.Fatalf("ParseManualHeading(security) = (%+v, %v)", h, ok)
	}

	for _, bad := range []string{
		"Plain intro\n**Round 1 review (Gemini)**",
		"**Round 1 review (Gemini)** extra",
		"**Round 0 review (Gemini)**",
		"**Round 01 review (Gemini)**",
		"**Round 1a review (Gemini)**",
		"**Round 1 review (   )**",
		"**Round 1 review (Gem(ini))**",
		"**Round 1 review (Gem\x00ini)**",
		"**Round 1 unknown (Gemini)**",
		"**Round 1**",
	} {
		if got, ok := ParseManualHeading(bad); ok {
			t.Errorf("ParseManualHeading(%q) = %+v, want false", bad, got)
		}
	}
}

func TestApplyReconciled(t *testing.T) {
	if got := ApplyReconciled(nil, map[string]string{"r1": "u"}); got != nil {
		t.Fatalf("empty ApplyReconciled = %+v, want nil", got)
	}
	runs := []ReviewRun{
		{ID: "r1", Role: StepReview, State: ReviewPosting},
		{ID: "r2", Role: StepSecurityReview, State: ReviewRunning},
	}
	got := ApplyReconciled(runs, map[string]string{
		"r1": "https://gh/r1",
		"r2": "https://gh/ignored",
	})
	if got[0].State != ReviewCompleted || got[0].Link != "https://gh/r1" ||
		got[1].State != ReviewRunning || got[1].Link != "" ||
		runs[0].State != ReviewPosting {
		t.Fatalf("ApplyReconciled = %+v (orig=%+v)", got, runs)
	}
}

func mustReview(t *testing.T, in forge.ReviewInput) forge.Review {
	t.Helper()
	rev, err := forge.NewReview(in)
	if err != nil {
		t.Fatal(err)
	}
	return rev
}

func TestReconcileRoundsManualReceiptsAndSharedNumbers(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	c1 := Input{Head: "c1", Detail: "ac1"}
	c2 := Input{Head: "c2", Detail: "ac1"}

	runs := []ReviewRun{
		{
			ID: "r4-primary", Role: StepReview, Round: 4, Input: c1,
			State: ReviewCompleted, Started: t1, Ended: t1.Add(time.Minute),
			Marker: "m4-p", Link: "https://gh/r4p",
			SecuritySignal: SignalYes, SecurityReason: "auth changed",
		},
		{
			ID: "r4-sec", Role: StepSecurityReview, Round: 4, Input: c1,
			State: ReviewPosting, Started: t1, Ended: t1.Add(2 * time.Minute),
			Marker: "m4-s",
		},
	}
	reviews := []forge.Review{
		mustReview(t, forge.ReviewInput{
			ID: "gh1", Ours: true, StateText: "COMMENTED",
			Commit: "c1", URL: "https://gh/r4p",
			Body: "**Round 4 review (Gemini)**\n" +
				form.ReceiptMarkerPrefix + "m4-p -->",
		}),
		mustReview(t, forge.ReviewInput{
			ID: "gh2", Ours: true, StateText: "COMMENTED",
			Commit: "c1", URL: "https://gh/r4s",
			Body: "**Round 4 security review (Gemini)**\n" +
				form.ReceiptMarkerPrefix + "m4-s -->",
		}),
		mustReview(t, forge.ReviewInput{
			ID: "gh-m2", Ours: true, StateText: "COMMENTED",
			Commit: "c0", URL: "https://gh/m2",
			Body: "**Round 2 review (Gemini)**\nManual round",
		}),
		mustReview(t, forge.ReviewInput{
			ID: "gh-m2s", Ours: true, StateText: "APPROVED",
			Commit: "c0", URL: "https://gh/m2s",
			Body: "**Round 2 security review (Gemini)**\nManual sec",
		}),
		mustReview(t, forge.ReviewInput{
			ID: "gh-m1", Ours: true, StateText: "COMMENTED",
			Commit: "c0", URL: "https://gh/m1",
			Body: "**Round 1 review (Gemini)**\nEarlier manual",
		}),
		mustReview(t, forge.ReviewInput{
			ID: "gh-other", Ours: false, StateText: "COMMENTED",
			Commit: "c0", Body: "**Round 9 review (Other)**\nIgnored",
		}),
		mustReview(t, forge.ReviewInput{
			ID: "gh-draft", Ours: false, StateText: "PENDING",
			Commit: "c0", Body: "**Round 8 review (Gemini)**\nDraft",
		}),
		mustReview(t, forge.ReviewInput{
			ID: "gh-plain", Ours: true, StateText: "COMMENTED",
			Commit: "c0", Body: "Plain comment without heading",
		}),
	}

	planC1 := ReconcileRounds(c1, runs, reviews)
	if planC1.NextRound[StepReview] != 4 ||
		planC1.NextRound[StepSecurityReview] != 4 ||
		planC1.HighestCounted != 4 ||
		planC1.ReconciledLinks["r4-sec"] != "https://gh/r4s" ||
		planC1.Signals[StepReview] != (SecuritySignalAnswer{
			Signal: SignalYes, Reason: "auth changed",
		}) ||
		!slices.Equal(planC1.ManualRounds[StepReview], []int{1, 2}) ||
		!slices.Equal(planC1.ManualRounds[StepSecurityReview], []int{2}) {
		t.Fatalf("planC1 = %+v", planC1)
	}

	planC2 := ReconcileRounds(c2, runs, reviews)
	if planC2.NextRound[StepReview] != 5 ||
		planC2.NextRound[StepSecurityReview] != 5 ||
		len(planC2.Signals) != 0 {
		t.Fatalf("planC2 = %+v", planC2)
	}
}

func TestReconcileRoundsProvisionalRetryFailureAndCancellation(t *testing.T) {
	c1 := Input{Head: "c1", Detail: "ac"}
	c2 := Input{Head: "c2", Detail: "ac"}

	failedAndCancelled := []ReviewRun{
		{ID: "f1", Role: StepReview, Round: 1, Input: c1, State: ReviewFailed},
		{ID: "x1", Role: StepReview, Round: 1, Input: c1, State: ReviewCancelled},
	}
	plan := ReconcileRounds(c2, failedAndCancelled, nil)
	if plan.NextRound[StepReview] != 1 || plan.HighestCounted != 0 {
		t.Fatalf("after fail+cancel on c1, c2 = %+v, want round 1", plan)
	}

	running := []ReviewRun{{
		ID: "r1", Role: StepReview, Round: 2, Input: c2, State: ReviewRunning,
	}}
	plan = ReconcileRounds(c2, running, nil)
	if plan.NextRound[StepReview] != 2 ||
		plan.NextRound[StepSecurityReview] != 2 {
		t.Fatalf("running provisional = %+v, want round 2", plan)
	}

	retrying := []ReviewRun{
		{
			ID: "c1-done", Role: StepReview, Round: 1, Input: c1,
			State: ReviewCompleted,
		},
		{
			ID: "c2-fail", Role: StepReview, Round: 2, Input: c2,
			State: ReviewFailed,
		},
	}
	plan = ReconcileRounds(c2, retrying, nil)
	if plan.NextRound[StepReview] != 2 ||
		plan.NextRound[StepSecurityReview] != 2 {
		t.Fatalf("retry provisional = %+v, want round 2", plan)
	}

	manualTook2 := []forge.Review{mustReview(t, forge.ReviewInput{
		ID: "m2", Ours: true, StateText: "COMMENTED",
		Body: "**Round 2 review (Gemini)**\nHand re-check",
	})}
	plan = ReconcileRounds(c2, retrying, manualTook2)
	if plan.NextRound[StepReview] != 3 ||
		plan.NextRound[StepSecurityReview] != 3 {
		t.Fatalf("intervening manual round 2 = %+v, want round 3", plan)
	}

	secFirst := []ReviewRun{
		{ID: "p-fail", Role: StepReview, Round: 2, Input: c2, State: ReviewFailed},
		{
			ID: "s-done", Role: StepSecurityReview, Round: 2, Input: c2,
			State: ReviewCompleted,
		},
	}
	plan = ReconcileRounds(c2, secFirst, nil)
	if plan.NextRound[StepReview] != 2 ||
		plan.NextRound[StepSecurityReview] != 2 ||
		plan.HighestCounted != 2 {
		t.Fatalf("security completed first = %+v, want round 2", plan)
	}

	wrongCommit := []ReviewRun{{
		ID: "post-1", Role: StepReview, Round: 2, Input: c2,
		State: ReviewPosting, Marker: "mk-wrong",
	}}
	wrongCommitRev := []forge.Review{mustReview(t, forge.ReviewInput{
		ID: "gh-wrong", Ours: true, StateText: "COMMENTED",
		Commit: "c1", URL: "https://gh/wrong",
		Body: "**Round 2 review (Gemini)**\n" +
			form.ReceiptMarkerPrefix + "mk-wrong -->",
	})}
	plan = ReconcileRounds(c2, wrongCommit, wrongCommitRev)
	if len(plan.ReconciledLinks) != 0 {
		t.Fatalf("wrong commit reconciled: %+v", plan.ReconciledLinks)
	}
}

func TestReconcileRoundsOpenFindingsChronologicalAndManualBoundary(
	t *testing.T,
) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	c1 := Input{Head: "c1", Detail: "ac"}
	c2 := Input{Head: "c2", Detail: "ac"}
	c3 := Input{Head: "c3", Detail: "ac"}

	runs := []ReviewRun{
		{
			ID: "s1", Role: StepSecurityReview, Round: 1, Input: c1,
			State: ReviewCompleted, Started: t1,
			MustChange: []form.MustChange{
				{Number: 1, Title: "Missing token check"},
				{Number: 2, Title: "Path traversal"},
			},
		},
		{
			ID: "s2-fail", Role: StepSecurityReview, Round: 2, Input: c2,
			State: ReviewFailed,
			Earlier: []form.EarlierStatus{
				{Round: 1, Number: 1, Settled: true, Why: "ignored"},
			},
		},
		{
			ID: "s2", Role: StepSecurityReview, Round: 2, Input: c2,
			State: ReviewCompleted, Started: t1.Add(2 * time.Minute),
			Ended: t1.Add(3 * time.Minute),
			Earlier: []form.EarlierStatus{
				{Round: 1, Number: 1, Settled: true, Why: "fixed"},
				{Round: 1, Number: 2, Settled: false, Why: "still vulnerable"},
				{Round: 1, Number: 9, Settled: false, Why: "manual item open"},
			},
		},
	}
	manualReviews := []forge.Review{mustReview(t, forge.ReviewInput{
		ID: "m3", Ours: true, StateText: "COMMENTED",
		Body: "**Round 3 security review (Gemini)**\n**Nothing must change**",
	})}

	plan := ReconcileRounds(c3, runs, manualReviews)
	wantOpen := []form.EarlierRef{{Round: 1, Number: 2}, {Round: 1, Number: 9}}
	if !slices.Equal(plan.OpenFindings[StepSecurityReview], wantOpen) {
		t.Fatalf("OpenFindings = %+v, want %+v",
			plan.OpenFindings[StepSecurityReview], wantOpen)
	}
	if plan.HighestCounted != 3 || plan.NextRound[StepReview] != 4 {
		t.Fatalf("manual round 3 should advance next round to 4: %+v", plan)
	}
	if len(plan.Signals) != 0 {
		t.Fatalf("manual review must not set signals: %+v", plan.Signals)
	}

	forcePushBack := []ReviewRun{
		{
			ID: "sec-r2", Role: StepSecurityReview, Round: 2, Input: c2,
			State: ReviewCompleted, Started: t1, Ended: t1.Add(2 * time.Minute),
			MustChange: []form.MustChange{{Number: 1, Title: "Leaky log"}},
		},
		{
			ID: "sec-r1-later", Role: StepSecurityReview, Round: 1, Input: c1,
			State: ReviewCompleted, Started: t1.Add(4 * time.Minute),
			Ended: t1.Add(5 * time.Minute),
			Earlier: []form.EarlierStatus{
				{Round: 2, Number: 1, Settled: true, Why: "Not present on c1"},
			},
		},
	}
	replayed := ReconcileRounds(c1, forcePushBack, nil)
	if len(replayed.OpenFindings[StepSecurityReview]) != 0 {
		t.Fatalf("later round-1 run must settle round-2 finding: %+v",
			replayed.OpenFindings)
	}
}
