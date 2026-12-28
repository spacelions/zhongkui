package pullrequest

import (
	"slices"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/assemble"
	"github.com/spacelions/zhongkui/internal/assemble/issue"
	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/workflow"
)

func TestLiveCountAndFreeSlots(t *testing.T) {
	runs := []assemblepullrequest.ReviewRun{
		{ID: "r1", State: assemblepullrequest.ReviewRunning},
		{ID: "r2", State: assemblepullrequest.ReviewPosting},
		{ID: "r3", State: assemblepullrequest.ReviewCompleted},
		{ID: "r4", State: assemblepullrequest.ReviewFailed},
		{ID: "r5", State: assemblepullrequest.ReviewCancelled},
	}
	if got := LiveCount(runs); got != 1 {
		t.Fatalf("LiveCount = %d, want 1", got)
	}
	if got := FreeSlots(2, runs); got != 1 {
		t.Fatalf("FreeSlots(2) = %d, want 1", got)
	}
	if got := FreeSlots(10, runs); got != 9 {
		t.Fatalf("FreeSlots(10) = %d, want 9", got)
	}
	if got := FreeSlots(0, runs); got != 0 {
		t.Fatalf("FreeSlots(0) = %d, want 0", got)
	}
	if got := FreeSlots(-1, runs); got != 0 {
		t.Fatalf("FreeSlots(-1) = %d, want 0", got)
	}
	full := []assemblepullrequest.ReviewRun{
		{ID: "a", State: assemblepullrequest.ReviewRunning},
		{ID: "b", State: assemblepullrequest.ReviewRunning},
		{ID: "c", State: assemblepullrequest.ReviewRunning},
	}
	if got := FreeSlots(2, full); got != 0 {
		t.Fatalf("FreeSlots(2, 3 running) = %d, want 0", got)
	}
}

func TestAllocateOrderingSlotsAndRoles(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	readyStart := func(role string, round int) assemblepullrequest.Decision {
		return assemblepullrequest.Decision{
			HasInput: true,
			Input:    assemblepullrequest.Input{Head: "aaa", Detail: "crit"},
			Vendor:   "gemini",
			Model:    "gemini-4-neon-xhigh",
			Path:     assemblepullrequest.ScopeFull,
			Criteria: assemble.Fact[issue.CriteriaResult]{
				Presence: assemble.Known,
				Value:    issue.CriteriaResult{HasIssue: true, IDs: []string{"AC1"}},
			},
			Rounds: assemblepullrequest.RoundPlan{
				NextRound: map[string]int{
					assemblepullrequest.StepReview:         round,
					assemblepullrequest.StepSecurityReview: round,
				},
			},
			Actions: []workflow.Action{{
				Kind: workflow.ActionStart, Step: role, Reason: "ready",
			}},
		}
	}

	// No free slots or non-positive limit or no candidates -> AllocateNone.
	cand := Candidate{
		Repository: "spacelions/zhongkui", Number: 10, CreatedAt: t0,
		Decision: readyStart(assemblepullrequest.StepReview, 1),
	}
	if got := Allocate(0, 0, []Candidate{cand}); got.Kind != AllocateNone {
		t.Fatalf("maxLiveRuns=0 -> %+v", got)
	}
	if got := Allocate(2, 2, []Candidate{cand}); got.Kind != AllocateNone {
		t.Fatalf("live=2/2 -> %+v", got)
	}
	if got := Allocate(10, 10, []Candidate{cand}); got.Kind != AllocateNone {
		t.Fatalf("live=10/10 -> %+v", got)
	}
	if got := Allocate(2, 0, nil); got.Kind != AllocateNone {
		t.Fatalf("empty candidates -> %+v", got)
	}

	// Older contender needing diff blocks a younger ready pull request.
	olderNeed := Candidate{
		Repository: "spacelions/zhongkui", Number: 5, CreatedAt: t0,
		Decision: assemblepullrequest.Decision{
			HasInput: true,
			Input:    assemblepullrequest.Input{Head: "bbb"},
			Actions: []workflow.Action{{
				Kind:   workflow.ActionNeed,
				Step:   assemblepullrequest.StepReview,
				Reason: "need diff",
			}},
		},
	}
	youngerReady := Candidate{
		Repository: "spacelions/zhongkui", Number: 6,
		CreatedAt: t0.Add(time.Minute),
		Decision:  readyStart(assemblepullrequest.StepReview, 1),
	}
	got := Allocate(2, 0, []Candidate{youngerReady, olderNeed})
	if got.Kind != AllocateNeed || got.Number != 5 ||
		got.Key != "spacelions/zhongkui#5" || got.Reason != "need diff" {
		t.Fatalf("older need = %+v", got)
	}

	// Tie-break by normalized Key (explicit Key lowercased).
	tieB := Candidate{
		Repository: "Spacelions/Zhongkui", Number: 20,
		Key: "Spacelions/Zhongkui#20", CreatedAt: t0,
		Decision: readyStart(assemblepullrequest.StepReview, 1),
	}
	tieA := Candidate{
		Repository: "Spacelions/Zhongkui", Number: 10,
		Key: "Spacelions/Zhongkui#10", CreatedAt: t0,
		Decision: readyStart(assemblepullrequest.StepReview, 1),
	}
	got = Allocate(2, 0, []Candidate{tieB, tieA})
	if got.Kind != AllocateStart || got.Number != 10 ||
		got.Key != "spacelions/zhongkui#10" {
		t.Fatalf("tie-break = %+v", got)
	}

	// Primary review comes before security review when both are actionable.
	bothRoles := Candidate{
		Repository: "spacelions/zhongkui", Number: 11, CreatedAt: t0,
		Decision: assemblepullrequest.Decision{
			HasInput: true,
			Input:    assemblepullrequest.Input{Head: "ccc"},
			Vendor:   "gemini",
			Model:    "gemini-4-neon-xhigh",
			Path:     assemblepullrequest.ScopeFull,
			Rounds: assemblepullrequest.RoundPlan{
				NextRound: map[string]int{
					assemblepullrequest.StepReview:         2,
					assemblepullrequest.StepSecurityReview: 2,
				},
			},
			Actions: []workflow.Action{
				{
					Kind: workflow.ActionStart,
					Step: assemblepullrequest.StepSecurityReview,
				},
				{
					Kind: workflow.ActionStart,
					Step: assemblepullrequest.StepReview,
				},
			},
		},
	}
	got = Allocate(2, 1, []Candidate{bothRoles})
	if got.Kind != AllocateStart ||
		got.Role != assemblepullrequest.StepReview || got.Round != 2 {
		t.Fatalf("primary before security = %+v", got)
	}

	// Security review starts when primary is not startable.
	secOnly := Candidate{
		Repository: "spacelions/zhongkui", Number: 12, CreatedAt: t0,
		Decision: readyStart(assemblepullrequest.StepSecurityReview, 3),
	}
	got = Allocate(10, 9, []Candidate{secOnly})
	if got.Kind != AllocateStart ||
		got.Role != assemblepullrequest.StepSecurityReview || got.Round != 3 {
		t.Fatalf("security start = %+v", got)
	}

	// Legacy, ended, skipped, stopping, or waiting candidates are skipped.
	ignored := []Candidate{
		{
			Repository: "o/r", Number: 1, CreatedAt: t0,
			Decision: assemblepullrequest.Decision{Legacy: true},
		},
		{
			Repository: "o/r", Number: 2, CreatedAt: t0,
			Decision: assemblepullrequest.Decision{Ended: true},
		},
		{
			Repository: "o/r", Number: 3, CreatedAt: t0,
			Decision: assemblepullrequest.Decision{Skipped: true},
		},
		{
			Repository: "o/r", Number: 4, CreatedAt: t0,
			Decision: assemblepullrequest.Decision{
				Actions: []workflow.Action{{
					Kind: workflow.ActionStop,
					Step: assemblepullrequest.StepReview,
				}},
			},
		},
		{
			Repository: "o/r", Number: 5, CreatedAt: t0,
			Decision: assemblepullrequest.Decision{
				Actions: []workflow.Action{{
					Kind: workflow.ActionWait,
					Step: assemblepullrequest.StepReview,
				}},
			},
		},
	}
	if got := Allocate(2, 0, ignored); got.Kind != AllocateNone {
		t.Fatalf("ignored candidates = %+v, want AllocateNone", got)
	}
}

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
		Role:   assemblepullrequest.StepReview,
		Round:  2,
		Vendor: "gemini",
		Criteria: issue.CriteriaResult{
			HasIssue: true,
			IDs:      critIDs,
		},
		Rounds: assemblepullrequest.RoundPlan{
			OpenFindings: map[string][]form.EarlierRef{
				assemblepullrequest.StepReview: openItems,
			},
			ManualRounds: map[string][]int{
				// Includes current round (2), duplicate (1), invalid (0).
				assemblepullrequest.StepReview: {0, 1, 1, 2, 3},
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
		Role:   assemblepullrequest.StepSecurityReview,
		Round:  1,
		Vendor: "gemini",
		Criteria: issue.CriteriaResult{
			HasIssue: true, IDs: []string{"AC1"},
		},
		Rounds: assemblepullrequest.RoundPlan{
			ManualRounds: map[string][]int{
				assemblepullrequest.StepSecurityReview: {1},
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
	c1 := assemblepullrequest.Input{
		Head: "1111111111111111111111111111111111111111",
	}
	c2 := assemblepullrequest.Input{
		Head: "2222222222222222222222222222222222222222",
	}
	c3 := assemblepullrequest.Input{
		Head: "3333333333333333333333333333333333333333",
	}

	runs := []assemblepullrequest.ReviewRun{
		{
			ID: "rev-1", Role: assemblepullrequest.StepReview, Round: 1,
			Input: c1, State: assemblepullrequest.ReviewCompleted, Started: t0,
			Ended:          t0.Add(time.Minute),
			SecuritySignal: assemblepullrequest.SignalNo,
		},
		{
			ID: "sec-2", Role: assemblepullrequest.StepSecurityReview, Round: 2,
			Input: c2, State: assemblepullrequest.ReviewCompleted,
			Started: t0.Add(2 * time.Minute),
			Ended:   t0.Add(3 * time.Minute),
			MustChange: []form.MustChange{
				{Number: 1, Title: "Missing path check"},
			},
		},
	}
	// A manual security review with heading Round 1 also exists on GitHub.
	reviews := []assemblepullrequest.SubmittedReview{{
		ID: "manual-1", State: "COMMENTED", ViewerDidAuthor: true,
		CommitOID: c1.Head,
		Body:      "**Round 1 security review (Gemini)**\n**Nothing must change**",
	}}

	// Force-push back to c1: NextRound[security] reuses round 1 while open
	// finding is from round 2 and manual round 1 shares the current round.
	backPlan := assemblepullrequest.ReconcileRounds(c1, runs, reviews)
	backSpec := BuildFormSpec(Allocation{
		Role:   assemblepullrequest.StepSecurityReview,
		Round:  backPlan.NextRound[assemblepullrequest.StepSecurityReview],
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
	fwdPlan := assemblepullrequest.ReconcileRounds(c3, runs, reviews)
	fwdSpec := BuildFormSpec(Allocation{
		Role:   assemblepullrequest.StepSecurityReview,
		Round:  fwdPlan.NextRound[assemblepullrequest.StepSecurityReview],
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
