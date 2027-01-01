package dashboard

import (
	"testing"
	"time"

	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker"
	"github.com/spacelions/zhongkui/internal/workflow"
)

func makePull(t *testing.T, number int, title, head string) forge.PullRequest {
	t.Helper()
	pr, err := forge.NewPullRequest(forge.PullRequestInput{
		Number: number, Title: title, Head: head, Repository: "o/r",
	})
	if err != nil {
		t.Fatal(err)
	}
	return pr
}

func TestProjectReviewLinesEmptyAndHidden(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	pullRequest := makePull(t, 1, "feat[SPA-0]: x", "h1")

	if got := projectReviewLines(
		now, nil, []forge.PullRequest{pullRequest}, nil,
	); got != nil {
		t.Fatalf("empty reviews = %+v", got)
	}
	if got := projectReviewLines(now, map[string]store.ReviewDecision{
		"o/r#1": {},
	}, nil, nil); got != nil {
		t.Fatalf("empty pull requests = %+v", got)
	}
	if got := projectReviewLines(now, map[string]store.ReviewDecision{
		"o/r#9": {HeadSHA: "h1", WaitReason: "wait"},
	}, []forge.PullRequest{pullRequest}, nil); got != nil {
		t.Fatalf("unmatched pull request = %+v", got)
	}

	// Skipped, empty pre-step WaitReason and done-only produce no lines.
	for name, dec := range map[string]store.ReviewDecision{
		"skipped":       {Skipped: true, WaitReason: "docs only"},
		"empty_prestep": {HeadSHA: "h1"},
		"done_only": {
			HeadSHA: "h1", HasInput: true, Path: "full",
			Actions: []store.ReviewAction{{
				Kind: string(workflow.ActionDone),
				Step: assemblepullrequest.StepReview,
			}},
		},
	} {
		got := projectReviewLines(
			now, map[string]store.ReviewDecision{"o/r#1": dec},
			[]forge.PullRequest{pullRequest}, nil,
		)
		if got != nil {
			t.Errorf("%s: got %+v, want nil", name, got)
		}
	}
}

func TestProjectReviewLinesStaleHeadAndCriteria(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	dec := store.ReviewDecision{
		HeadSHA: "h1", Criteria: "## Acceptance criteria\n- AC1: old",
		HasInput: true, Path: "full", Vendor: "gemini", PrimaryRound: 1,
		Actions: []store.ReviewAction{{
			Kind: string(workflow.ActionStart),
			Step: assemblepullrequest.StepReview,
		}},
	}
	issueOld := mustIssue(t, tracker.IssueFields{
		ID: "i1", Identifier: "SPA-10",
		Description: "## Acceptance criteria\n- AC1: old",
	})
	issueNew := mustIssue(t, tracker.IssueFields{
		ID: "i1", Identifier: "SPA-10",
		Description: "## Acceptance criteria\n- AC1: new",
	})
	issueBad := mustIssue(t, tracker.IssueFields{
		ID: "i1", Identifier: "SPA-10", Description: "no criteria section",
	})

	// Matching head and matching criteria -> shown.
	pullRequest := makePull(t, 1, "feat[SPA-10]: linked", "h1")
	got := projectReviewLines(
		now, map[string]store.ReviewDecision{"o/r#1": dec},
		[]forge.PullRequest{pullRequest}, []tracker.Issue{issueOld},
	)
	if len(got["o/r#1"]) != 1 || got["o/r#1"][0].Status != LineWaiting ||
		got["o/r#1"][0].Reason != "waiting to start" ||
		!got["o/r#1"][0].Since.Equal(now) {
		t.Fatalf("matching = %+v", got)
	}

	// Head changed -> immediately hidden.
	if got := projectReviewLines(
		now, map[string]store.ReviewDecision{"o/r#1": dec},
		[]forge.PullRequest{makePull(t, 1, "feat[SPA-10]: linked", "h2")},
		[]tracker.Issue{issueOld},
	); got != nil {
		t.Fatalf("stale head not hidden: %+v", got)
	}

	// Linked issue criteria changed -> immediately hidden.
	if got := projectReviewLines(
		now, map[string]store.ReviewDecision{"o/r#1": dec},
		[]forge.PullRequest{pullRequest}, []tracker.Issue{issueNew},
	); got != nil {
		t.Fatalf("stale criteria not hidden: %+v", got)
	}

	// Title edited to [SPA-0] or untagged (empty criteria) -> hidden.
	for _, title := range []string{"feat[SPA-0]: skip", "feat: untagged"} {
		if got := projectReviewLines(
			now, map[string]store.ReviewDecision{"o/r#1": dec},
			[]forge.PullRequest{makePull(t, 1, title, "h1")},
			[]tracker.Issue{issueOld},
		); got != nil {
			t.Fatalf("title %q not hidden: %+v", title, got)
		}
	}

	// Missing, ambiguous or unparseable open issue -> cannot resolve, keep shown.
	for name, issues := range map[string][]tracker.Issue{
		"missing": nil,
		"ambiguous": {
			issueOld,
			mustIssue(t, tracker.IssueFields{ID: "i2", Identifier: "spa-10"}),
		},
		"unparseable": {issueBad},
	} {
		got := projectReviewLines(
			now, map[string]store.ReviewDecision{"o/r#1": dec},
			[]forge.PullRequest{pullRequest}, issues,
		)
		if len(got["o/r#1"]) != 1 {
			t.Errorf("%s: got %+v, want 1 line", name, got)
		}
	}
}

func TestProjectReviewLinesPreStepAndRoles(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	earlier := now.Add(-10 * time.Minute)
	retryAt := now.Add(5 * time.Minute)

	// Pre-step blocked (no input, zero due, non-waiting failure).
	forkPull := makePull(t, 1, "feat[SPA-0]: fork", "h1")
	forkDec := store.ReviewDecision{
		HeadSHA: "h1", WaitReason: "pull request is from a fork",
		WaitSince: map[string]time.Time{"": earlier},
		Actions: []store.ReviewAction{{
			Kind: string(workflow.ActionWait),
			Step: assemblepullrequest.StepReview,
		}},
	}
	got := projectReviewLines(
		now, map[string]store.ReviewDecision{"o/r#1": forkDec},
		[]forge.PullRequest{forkPull}, nil,
	)
	if len(got["o/r#1"]) != 1 || got["o/r#1"][0].Status != LineBlocked ||
		!got["o/r#1"][0].Since.Equal(earlier) {
		t.Fatalf("fork pre-step = %+v", got)
	}

	// Pre-step transient poll wait (zero due, "waiting for ...") -> LineWaiting.
	pollWait := store.ReviewDecision{
		HeadSHA: "h1", WaitReason: "waiting for current GitHub poll",
		WaitSince: map[string]time.Time{"": earlier},
		Actions: []store.ReviewAction{{
			Kind: string(workflow.ActionWait),
			Step: assemblepullrequest.StepReview,
		}},
	}
	got = projectReviewLines(
		now, map[string]store.ReviewDecision{"o/r#1": pollWait},
		[]forge.PullRequest{forkPull}, nil,
	)
	if len(got["o/r#1"]) != 1 || got["o/r#1"][0].Status != LineWaiting {
		t.Fatalf("transient poll wait = %+v", got)
	}

	// Pre-step waiting with RetryAt (e.g. git diff retry backoff).
	backoffDec := store.ReviewDecision{
		HeadSHA: "h1", HasInput: true, Vendor: "gemini",
		WaitReason: "git fetch failed", WaitDue: retryAt,
		Actions: []store.ReviewAction{{
			Kind: string(workflow.ActionWait),
			Step: assemblepullrequest.StepReview, Due: retryAt,
		}},
	}
	got = projectReviewLines(
		now, map[string]store.ReviewDecision{"o/r#1": backoffDec},
		[]forge.PullRequest{forkPull}, nil,
	)
	if len(got["o/r#1"]) != 1 || got["o/r#1"][0].Status != LineWaiting ||
		!got["o/r#1"][0].RetryAt.Equal(retryAt) {
		t.Fatalf("backoff pre-step = %+v", got)
	}

	// Pre-step ActionAsk with HasInput=false and non-zero WaitDue -> LineBlocked.
	askPre := store.ReviewDecision{
		HeadSHA: "h1", WaitReason: "need human", WaitDue: retryAt,
		Actions: []store.ReviewAction{{
			Kind: string(workflow.ActionAsk),
			Step: assemblepullrequest.StepReview,
		}},
	}
	got = projectReviewLines(
		now, map[string]store.ReviewDecision{"o/r#1": askPre},
		[]forge.PullRequest{forkPull}, nil,
	)
	if len(got["o/r#1"]) != 1 || got["o/r#1"][0].Status != LineBlocked {
		t.Fatalf("ask pre-step = %+v", got)
	}

	// Role lines: primary ActionStart, security ActionWait hidden; then
	// primary ActionAsk + security ActionStart both shown with rounds & Since.
	waitSec := store.ReviewDecision{
		HeadSHA: "h1", HasInput: true, Path: "full", Vendor: "gemini",
		PrimaryRound: 1, SecurityRound: 1,
		WaitSince: map[string]time.Time{assemblepullrequest.StepReview: earlier},
		Actions: []store.ReviewAction{
			{
				Kind: string(workflow.ActionStart),
				Step: assemblepullrequest.StepReview,
			},
			{
				Kind: string(workflow.ActionWait),
				Step: assemblepullrequest.StepSecurityReview,
			},
		},
	}
	got = projectReviewLines(
		now, map[string]store.ReviewDecision{"o/r#1": waitSec},
		[]forge.PullRequest{forkPull}, nil,
	)
	if len(got["o/r#1"]) != 1 ||
		got["o/r#1"][0].Role != assemblepullrequest.StepReview ||
		!got["o/r#1"][0].Since.Equal(earlier) {
		t.Fatalf("hidden security wait = %+v", got)
	}

	both := store.ReviewDecision{
		HeadSHA: "h1", HasInput: true, Path: "full", Vendor: "gemini",
		PrimaryRound: 2, SecurityRound: 3,
		WaitSince: map[string]time.Time{
			assemblepullrequest.StepReview:         earlier,
			assemblepullrequest.StepSecurityReview: earlier,
		},
		Actions: []store.ReviewAction{
			{
				Kind: string(workflow.ActionAsk),
				Step: assemblepullrequest.StepReview, Reason: "3 failures",
			},
			{
				Kind: string(workflow.ActionStart),
				Step: assemblepullrequest.StepSecurityReview,
			},
		},
	}
	got = projectReviewLines(
		now, map[string]store.ReviewDecision{"o/r#1": both},
		[]forge.PullRequest{forkPull}, nil,
	)
	lines := got["o/r#1"]
	if len(lines) != 2 || lines[0].Status != LineBlocked ||
		lines[0].Round != 2 || lines[0].Reason != "3 failures" ||
		lines[1].Role != assemblepullrequest.StepSecurityReview ||
		lines[1].Round != 3 || lines[1].Reason != "waiting to start" {
		t.Fatalf("both roles = %+v", lines)
	}
}
