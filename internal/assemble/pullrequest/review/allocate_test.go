package review

import (
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/assemble"
	"github.com/spacelions/zhongkui/internal/assemble/issue"
	"github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/workflow"
)

func TestLiveCountAndFreeSlots(t *testing.T) {
	runs := []pullrequest.ReviewRun{
		{ID: "r1", State: pullrequest.ReviewRunning},
		{ID: "r2", State: pullrequest.ReviewPosting},
		{ID: "r3", State: pullrequest.ReviewCompleted},
		{ID: "r4", State: pullrequest.ReviewFailed},
		{ID: "r5", State: pullrequest.ReviewCancelled},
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
	full := []pullrequest.ReviewRun{
		{ID: "a", State: pullrequest.ReviewRunning},
		{ID: "b", State: pullrequest.ReviewRunning},
		{ID: "c", State: pullrequest.ReviewRunning},
	}
	if got := FreeSlots(2, full); got != 0 {
		t.Fatalf("FreeSlots(2, 3 running) = %d, want 0", got)
	}
}

func TestAllocateOrderingSlotsAndRoles(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	readyStart := func(role string, round int) pullrequest.Decision {
		return pullrequest.Decision{
			HasInput: true,
			Input:    pullrequest.Input{Head: "aaa", Detail: "crit"},
			Vendor:   "gemini",
			Model:    "gemini-4-neon-xhigh",
			Path:     pullrequest.ScopeFull,
			Criteria: assemble.Fact[issue.CriteriaResult]{
				Presence: assemble.Known,
				Value:    issue.CriteriaResult{HasIssue: true, IDs: []string{"AC1"}},
			},
			Rounds: pullrequest.RoundPlan{
				NextRound: map[string]int{
					pullrequest.StepReview:         round,
					pullrequest.StepSecurityReview: round,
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
		Decision: readyStart(pullrequest.StepReview, 1),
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
		Decision: pullrequest.Decision{
			HasInput: true,
			Input:    pullrequest.Input{Head: "bbb"},
			Actions: []workflow.Action{{
				Kind:   workflow.ActionNeed,
				Step:   pullrequest.StepReview,
				Reason: "need diff",
			}},
		},
	}
	youngerReady := Candidate{
		Repository: "spacelions/zhongkui", Number: 6,
		CreatedAt: t0.Add(time.Minute),
		Decision:  readyStart(pullrequest.StepReview, 1),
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
		Decision: readyStart(pullrequest.StepReview, 1),
	}
	tieA := Candidate{
		Repository: "Spacelions/Zhongkui", Number: 10,
		Key: "Spacelions/Zhongkui#10", CreatedAt: t0,
		Decision: readyStart(pullrequest.StepReview, 1),
	}
	got = Allocate(2, 0, []Candidate{tieB, tieA})
	if got.Kind != AllocateStart || got.Number != 10 ||
		got.Key != "spacelions/zhongkui#10" {
		t.Fatalf("tie-break = %+v", got)
	}

	// Primary review comes before security review when both are actionable.
	bothRoles := Candidate{
		Repository: "spacelions/zhongkui", Number: 11, CreatedAt: t0,
		Decision: pullrequest.Decision{
			HasInput: true,
			Input:    pullrequest.Input{Head: "ccc"},
			Vendor:   "gemini",
			Model:    "gemini-4-neon-xhigh",
			Path:     pullrequest.ScopeFull,
			Rounds: pullrequest.RoundPlan{
				NextRound: map[string]int{
					pullrequest.StepReview:         2,
					pullrequest.StepSecurityReview: 2,
				},
			},
			Actions: []workflow.Action{
				{Kind: workflow.ActionStart, Step: pullrequest.StepSecurityReview},
				{Kind: workflow.ActionStart, Step: pullrequest.StepReview},
			},
		},
	}
	got = Allocate(2, 1, []Candidate{bothRoles})
	if got.Kind != AllocateStart || got.Role != pullrequest.StepReview ||
		got.Round != 2 {
		t.Fatalf("primary before security = %+v", got)
	}

	// Security review starts when primary is not startable.
	secOnly := Candidate{
		Repository: "spacelions/zhongkui", Number: 12, CreatedAt: t0,
		Decision: readyStart(pullrequest.StepSecurityReview, 3),
	}
	got = Allocate(10, 9, []Candidate{secOnly})
	if got.Kind != AllocateStart || got.Role != pullrequest.StepSecurityReview ||
		got.Round != 3 {
		t.Fatalf("security start = %+v", got)
	}

	// Legacy, ended, skipped, stopping, or waiting candidates are skipped.
	ignored := []Candidate{
		{
			Repository: "o/r", Number: 1, CreatedAt: t0,
			Decision: pullrequest.Decision{Legacy: true},
		},
		{
			Repository: "o/r", Number: 2, CreatedAt: t0,
			Decision: pullrequest.Decision{Ended: true},
		},
		{
			Repository: "o/r", Number: 3, CreatedAt: t0,
			Decision: pullrequest.Decision{Skipped: true},
		},
		{
			Repository: "o/r", Number: 4, CreatedAt: t0,
			Decision: pullrequest.Decision{
				Actions: []workflow.Action{{
					Kind: workflow.ActionStop, Step: pullrequest.StepReview,
				}},
			},
		},
		{
			Repository: "o/r", Number: 5, CreatedAt: t0,
			Decision: pullrequest.Decision{
				Actions: []workflow.Action{{
					Kind: workflow.ActionWait, Step: pullrequest.StepReview,
				}},
			},
		},
	}
	if got := Allocate(2, 0, ignored); got.Kind != AllocateNone {
		t.Fatalf("ignored candidates = %+v, want AllocateNone", got)
	}
}
