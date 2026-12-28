package review

import (
	"slices"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/assemble/issue"
	"github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/check/form"
)

func TestReviewerDisplayName(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"", ""},
		{"   ", ""},
		{"gemini", "Gemini"},
		{"  gemini ", "Gemini"},
		{"Gemini", "Gemini"},
		{"claude", "Claude"},
	}
	for _, tt := range tests {
		if got := ReviewerDisplayName(tt.in); got != tt.want {
			t.Errorf("ReviewerDisplayName(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestBuildFormSpecAndValidateSpec(t *testing.T) {
	openItems := []form.EarlierRef{{Round: 1, Number: 1}}
	critIDs := []string{"AC1", "AC2"}
	alloc := Allocation{
		Kind:   AllocateStart,
		Role:   pullrequest.StepReview,
		Round:  2,
		Vendor: "gemini",
		Criteria: issue.CriteriaResult{
			HasIssue: true,
			IDs:      critIDs,
		},
		Rounds: pullrequest.RoundPlan{
			OpenFindings: map[string][]form.EarlierRef{
				pullrequest.StepReview: openItems,
			},
			ManualRounds: map[string][]int{
				// Includes current round (2), duplicate (1), invalid (0).
				pullrequest.StepReview: {0, 1, 1, 2, 3},
			},
		},
	}
	spec := BuildFormSpec(alloc)
	if err := form.ValidateSpec(spec); err != nil {
		t.Fatalf("ValidateSpec(primary) failed: %v (spec=%+v)", err, spec)
	}
	if spec.Form != form.Review || spec.Version != form.Version ||
		spec.Reviewer != "Gemini" || spec.Round != 2 || !spec.HasIssue ||
		!slices.Equal(spec.EarlierOpen, openItems) ||
		!slices.Equal(spec.ManualRounds, []int{1, 3}) ||
		!slices.Equal(spec.Criteria, critIDs) {
		t.Fatalf("unexpected primary spec: %+v", spec)
	}

	// Mutating spec slices does not alias alloc slices.
	spec.EarlierOpen[0].Number = 99
	spec.Criteria[0] = "MUTATED"
	if openItems[0].Number != 1 || critIDs[0] != "AC1" {
		t.Fatal("BuildFormSpec aliased input slices")
	}

	// Primary review without linked issue omits criteria even if IDs set.
	noIssue := alloc
	noIssue.Criteria = issue.CriteriaResult{
		HasIssue: false, IDs: []string{"STRAY"}, Unnumbered: true,
	}
	noIssueSpec := BuildFormSpec(noIssue)
	if err := form.ValidateSpec(noIssueSpec); err != nil {
		t.Fatalf("ValidateSpec(no issue) failed: %v", err)
	}
	if noIssueSpec.HasIssue || len(noIssueSpec.Criteria) != 0 ||
		noIssueSpec.UnnumberedCriteria {
		t.Fatalf("no-issue spec retained criteria: %+v", noIssueSpec)
	}

	// Unnumbered criteria are preserved when HasIssue is true.
	unnumbered := alloc
	unnumbered.Criteria = issue.CriteriaResult{
		HasIssue: true, Unnumbered: true, Text: "- works",
	}
	unnumberedSpec := BuildFormSpec(unnumbered)
	if err := form.ValidateSpec(unnumberedSpec); err != nil {
		t.Fatalf("ValidateSpec(unnumbered) failed: %v", err)
	}
	if !unnumberedSpec.HasIssue || !unnumberedSpec.UnnumberedCriteria ||
		len(unnumberedSpec.Criteria) != 0 {
		t.Fatalf("unnumbered spec = %+v", unnumberedSpec)
	}

	// Security review uses form.SecurityReview and omits criteria fields,
	// excluding its own round number from ManualRounds.
	secAlloc := Allocation{
		Kind:   AllocateStart,
		Role:   pullrequest.StepSecurityReview,
		Round:  1,
		Vendor: "gemini",
		Criteria: issue.CriteriaResult{
			HasIssue: true, IDs: []string{"AC1"},
		},
		Rounds: pullrequest.RoundPlan{
			ManualRounds: map[string][]int{
				pullrequest.StepSecurityReview: {1},
			},
		},
	}
	secSpec := BuildFormSpec(secAlloc)
	if err := form.ValidateSpec(secSpec); err != nil {
		t.Fatalf("ValidateSpec(security with manual round 1) failed: %v", err)
	}
	if secSpec.Form != form.SecurityReview || secSpec.HasIssue ||
		len(secSpec.Criteria) != 0 || len(secSpec.ManualRounds) != 0 {
		t.Fatalf("security spec = %+v", secSpec)
	}
}

func TestBuildFormSpecForcePushForwardAndBack(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	c1 := pullrequest.Input{Head: "1111111111111111111111111111111111111111"}
	c2 := pullrequest.Input{Head: "2222222222222222222222222222222222222222"}
	c3 := pullrequest.Input{Head: "3333333333333333333333333333333333333333"}

	runs := []pullrequest.ReviewRun{
		{
			ID: "rev-1", Role: pullrequest.StepReview, Round: 1, Input: c1,
			State: pullrequest.ReviewCompleted, Started: t0,
			Ended:          t0.Add(time.Minute),
			SecuritySignal: pullrequest.SignalNo,
		},
		{
			ID: "sec-2", Role: pullrequest.StepSecurityReview, Round: 2, Input: c2,
			State: pullrequest.ReviewCompleted, Started: t0.Add(2 * time.Minute),
			Ended: t0.Add(3 * time.Minute),
			MustChange: []form.MustChange{
				{Number: 1, Title: "Missing path check"},
			},
		},
	}
	// A manual security review with heading Round 1 also exists on GitHub.
	reviews := []pullrequest.SubmittedReview{{
		ID: "manual-1", State: "COMMENTED", ViewerDidAuthor: true,
		CommitOID: c1.Head,
		Body:      "**Round 1 security review (Gemini)**\n**Nothing must change**",
	}}

	// Force-push back to c1: NextRound[security] reuses round 1 while open
	// finding is from round 2 and manual round 1 shares the current round.
	backPlan := pullrequest.ReconcileRounds(c1, runs, reviews)
	backSpec := BuildFormSpec(Allocation{
		Role:   pullrequest.StepSecurityReview,
		Round:  backPlan.NextRound[pullrequest.StepSecurityReview],
		Vendor: "gemini",
		Rounds: backPlan,
	})
	if err := form.ValidateSpec(backSpec); err != nil {
		t.Fatalf("ValidateSpec(force-push back) failed: %v", err)
	}
	wantOpen := []form.EarlierRef{{Round: 2, Number: 1}}
	if backSpec.Round != 1 || !slices.Equal(backSpec.EarlierOpen, wantOpen) ||
		len(backSpec.ManualRounds) != 0 {
		t.Fatalf("force-push back spec = %+v", backSpec)
	}
	backResult := `{"form":"zk security review","version":1,` +
		`"verdict":"nothing must change","must_change":[],` +
		`"earlier":[{"round":2,"number":1,"settled":true,` +
		`"why":"Change reverted on earlier commit"}],` +
		`"text":"**Round 1 security review (Gemini)**\n` +
		`**Nothing must change**\nSettled."}`
	if _, err := form.Validate(backSpec, []byte(backResult)); err != nil {
		t.Fatalf("Validate(force-push back) failed: %v", err)
	}

	// Force-push forward to c3: NextRound[security] advances to round 3,
	// preserving both round 2 open finding and round 1 manual review.
	fwdPlan := pullrequest.ReconcileRounds(c3, runs, reviews)
	fwdSpec := BuildFormSpec(Allocation{
		Role:   pullrequest.StepSecurityReview,
		Round:  fwdPlan.NextRound[pullrequest.StepSecurityReview],
		Vendor: "gemini",
		Rounds: fwdPlan,
	})
	if err := form.ValidateSpec(fwdSpec); err != nil {
		t.Fatalf("ValidateSpec(force-push forward) failed: %v", err)
	}
	if fwdSpec.Round != 3 || !slices.Equal(fwdSpec.EarlierOpen, wantOpen) ||
		!slices.Equal(fwdSpec.ManualRounds, []int{1}) {
		t.Fatalf("force-push forward spec = %+v", fwdSpec)
	}
}
