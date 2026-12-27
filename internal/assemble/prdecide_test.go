package assemble

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/check"
	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/workflow"
)

func TestEvaluateSecurityQuestion(t *testing.T) {
	scanRule := &config.Question{
		YesIf: []config.Rule{
			{
				Fact:    config.FactChangedFiles,
				Matches: []string{"internal/auth/**", ".zhongkui/**"},
			},
			{
				Fact:     config.FactAddedLines,
				Contains: []string{"os/exec", "os.Getenv"},
			},
		},
	}

	if ans := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path: check.ScopeSkip,
	}); ans.Kind != workflow.AnswerNo {
		t.Fatalf("ScopeSkip = %+v, want AnswerNo", ans)
	}

	// Changed-file mechanical match returns AnswerYes even when 5a says no.
	ans := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:          check.ScopeFull,
		Rule:          scanRule,
		ChangedFiles:  []string{"internal/auth/key.go"},
		PrimarySignal: workflow.SignalNo,
	})
	if ans.Kind != workflow.AnswerYes ||
		!strings.Contains(ans.Reason, "internal/auth/key.go") {
		t.Fatalf("path match with 5a=no = %+v, want AnswerYes", ans)
	}

	// Added-line match is case-sensitive literal containment.
	noCaseMatch := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:         check.ScopeFull,
		Rule:         scanRule,
		ChangedFiles: []string{"internal/plain/a.go"},
		AddedLines:   []string{`import "OS/EXEC"`, `os.getenv("X")`},
	})
	if noCaseMatch.Kind != workflow.AnswerWait {
		t.Fatalf("wrong-case added lines = %+v, want AnswerWait", noCaseMatch)
	}

	lineMatch := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:         check.ScopeFull,
		Rule:         scanRule,
		ChangedFiles: []string{"internal/plain/a.go"},
		AddedLines:   []string{`cmd := os.Getenv("HOME")`},
	})
	if lineMatch.Kind != workflow.AnswerYes ||
		!strings.Contains(lineMatch.Reason, "os.Getenv") {
		t.Fatalf("added-line match = %+v, want AnswerYes", lineMatch)
	}

	// Nil rule disables only mechanical match; open item and 5a escalation stay.
	openFinding := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:                check.ScopeFull,
		Rule:                nil,
		ChangedFiles:        []string{"internal/auth/key.go"},
		HasOpenSecurityItem: true,
		PrimarySignal:       workflow.SignalNo,
	})
	if openFinding.Kind != workflow.AnswerYes ||
		!strings.Contains(openFinding.Reason, "open must-change") {
		t.Fatalf("open finding with nil rule = %+v, want AnswerYes", openFinding)
	}

	escalatedUnsure := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:          check.ScopeFull,
		Rule:          nil,
		PrimarySignal: workflow.SignalUnsure,
		PrimaryReason: "touches shell quoting",
	})
	if escalatedUnsure.Kind != workflow.AnswerYes ||
		!strings.Contains(escalatedUnsure.Reason, "touches shell quoting") {
		t.Fatalf("5a unsure with nil rule = %+v, want AnswerYes",
			escalatedUnsure)
	}

	// Protected-document path skips mechanical scan but honors 5a escalation.
	protDocWait := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path: check.ScopeProtectedDocs,
		Rule: &config.Question{
			YesIf: []config.Rule{{
				Fact: config.FactChangedFiles, Matches: []string{"AGENTS.md"},
			}},
		},
		ChangedFiles: []string{"AGENTS.md"},
	})
	if protDocWait.Kind != workflow.AnswerWait {
		t.Fatalf("protected doc should not use mechanical scan: %+v",
			protDocWait)
	}

	protDocYes := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:          check.ScopeProtectedDocs,
		PrimarySignal: workflow.SignalYes,
	})
	if protDocYes.Kind != workflow.AnswerYes ||
		!strings.Contains(protDocYes.Reason, "review answered yes") {
		t.Fatalf("protected doc 5a yes = %+v, want AnswerYes", protDocYes)
	}

	noneNo := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:          check.ScopeFull,
		Rule:          scanRule,
		ChangedFiles:  []string{"internal/plain/a.go"},
		PrimarySignal: workflow.SignalNo,
	})
	if noneNo.Kind != workflow.AnswerNo {
		t.Fatalf("no trigger + 5a no = %+v, want AnswerNo", noneNo)
	}
}

func TestDecidePRWorkflowEndToEnd(t *testing.T) {
	now := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
	f := basePRFacts()
	f.Settings.Content = validPRSettingsWithScanTOML
	f.CheckAttempts = []check.Attempt{
		{
			Kind: check.CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: now,
		},
		{
			Kind: check.CheckRun, Name: "Protected files", AppID: 6324361,
			Status: "COMPLETED", Conclusion: "FAILURE", CompletedAt: now,
		},
	}

	// 1. Cheap facts + CI pass, diff absent -> ActionNeed diff.
	dec := DecidePR(now, f)
	if len(dec.Actions) != 1 || dec.Actions[0].Kind != workflow.ActionNeed ||
		dec.StepsReady {
		t.Fatalf("missing diff = %+v, want ActionNeed", dec)
	}

	// 2. Auth code changed -> both review and security review start in order.
	f.Diff = DiffFact{
		Presence: workflow.Known, MainSHA: f.MainSHA, HeadSHA: f.HeadSHA,
		MergeBase: f.MainSHA, ChangedFiles: []string{"internal/auth/key.go"},
	}
	dec = DecidePR(now, f)
	if dec.Path != check.ScopeFull || !dec.StepsReady ||
		len(dec.Actions) != 3 ||
		dec.Actions[1].Kind != workflow.ActionStart ||
		dec.Actions[1].Step != StepReview ||
		dec.Actions[2].Kind != workflow.ActionStart ||
		dec.Actions[2].Step != StepSecurityReview {
		t.Fatalf("auth PR = %+v", dec)
	}

	// 3. Docs-only PR skips reviews.
	docsPR := f
	docsPR.Diff.ChangedFiles = []string{"README.md"}
	if d := DecidePR(now, docsPR); !d.Skipped ||
		d.Path != check.ScopeSkip || d.Actions[0].Kind != workflow.ActionDone {
		t.Fatalf("docs PR = %+v, want Skipped", d)
	}

	// 4. CI failing waits before diff fetch.
	ciFail := f
	ciFail.CheckAttempts = slices.Clone(f.CheckAttempts)
	ciFail.CheckAttempts[0].Conclusion = "FAILURE"
	ciFail.Diff = DiffFact{Presence: workflow.Absent}
	if d := DecidePR(now, ciFail); d.Actions[0].Kind != workflow.ActionWait ||
		d.StepsReady || !strings.Contains(d.WaitReason, "Lint") {
		t.Fatalf("CI fail = %+v, want Wait on Lint", d)
	}

	// 5. Head commit change stops running reviews immediately.
	oldInput := workflow.Input{Head: "oldsha", Detail: dec.Input.Detail}
	headChanged := ciFail
	headChanged.Runs = []workflow.StepRun{{
		ID: "live-1", Step: StepReview, Round: 1, Input: oldInput,
		State: workflow.RunRunning, Started: now,
	}}
	if d := DecidePR(now, headChanged); len(d.Actions) != 1 ||
		d.Actions[0].Kind != workflow.ActionStop ||
		d.Actions[0].Reason != "head commit changed" {
		t.Fatalf("head change stop = %+v", d)
	}

	// 6. Criteria change while both run stops both in step order.
	critChanged := f
	critChanged.Runs = []workflow.StepRun{
		{
			ID: "live-sec", Step: StepSecurityReview, Round: 1,
			Input: workflow.Input{Head: f.HeadSHA, Detail: "old criteria"},
			State: workflow.RunRunning, Started: now,
		},
		{
			ID: "live-rev", Step: StepReview, Round: 1,
			Input: workflow.Input{Head: f.HeadSHA, Detail: "old criteria"},
			State: workflow.RunRunning, Started: now,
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
	merged.Runs = []workflow.StepRun{{
		ID: "live-1", Step: StepReview, Round: 1, Input: dec.Input,
		State: workflow.RunRunning, Started: now,
	}}
	if d := DecidePR(now, merged); !d.Ended || len(d.Actions) != 1 ||
		d.Actions[0].Kind != workflow.ActionStop ||
		d.Actions[0].Reason != "pull request is merged" {
		t.Fatalf("merged PR = %+v", d)
	}

	// 8. Reconciled posting primary with security=yes immediately starts 5b,
	// while non-author receipt markers and PENDING reviews are ignored.
	reconcilePR := f
	reconcilePR.Diff.ChangedFiles = []string{"internal/plain/a.go"}
	reconcilePR.Runs = []workflow.StepRun{{
		ID: "post-1", Step: StepReview, Round: 1, Input: dec.Input,
		State: workflow.RunPosting, Marker: "mk1",
		Signal: workflow.SignalYes, SignalReason: "sensitive",
	}}
	reconcilePR.Reviews = []SubmittedPRReview{{
		ID: "gh1", ViewerDidAuthor: true, State: "COMMENTED",
		CommitOID: f.HeadSHA, URL: "https://gh/1",
		Body: "**Round 1 review (Gemini)**\n" +
			check.ReceiptMarkerPrefix + "mk1 -->",
	}}
	if d := DecidePR(now, reconcilePR); d.Actions[1].Kind != workflow.ActionDone ||
		d.Actions[2].Kind != workflow.ActionStart {
		t.Fatalf("reconciled posting = %+v", d)
	}

	// 8a. A review with ViewerDidAuthor=false carrying a valid receipt marker
	// is NOT matched as zk's own review, does not advance the round, and does
	// not satisfy the step.
	forgedReceipt := reconcilePR
	forgedReceipt.Reviews = []SubmittedPRReview{{
		ID: "gh-other", ViewerDidAuthor: false, State: "COMMENTED",
		CommitOID: f.HeadSHA, URL: "https://gh/other",
		Body: "**Round 1 review (Gemini)**\n" +
			check.ReceiptMarkerPrefix + "mk1 -->",
	}}
	if d := DecidePR(now, forgedReceipt); len(d.Rounds.ReconciledLinks) != 0 ||
		d.Rounds.HighestCounted != 0 ||
		d.Actions[1].Kind != workflow.ActionWait ||
		d.Actions[2].Kind != workflow.ActionWait {
		t.Fatalf("non-author receipt must not reconcile = %+v", d)
	}

	// 8b. A review with State=PENDING is ignored for both receipt matching
	// and manual round counting.
	pendingReceipt := reconcilePR
	pendingReceipt.Reviews = []SubmittedPRReview{{
		ID: "gh-pending", ViewerDidAuthor: true, State: "PENDING",
		CommitOID: f.HeadSHA, URL: "https://gh/pending",
		Body: "**Round 1 review (Gemini)**\n" +
			check.ReceiptMarkerPrefix + "mk1 -->",
	}}
	if d := DecidePR(now, pendingReceipt); len(d.Rounds.ReconciledLinks) != 0 ||
		d.Rounds.HighestCounted != 0 ||
		d.Actions[1].Kind != workflow.ActionWait ||
		d.Actions[2].Kind != workflow.ActionWait {
		t.Fatalf("PENDING review with receipt must be ignored = %+v", d)
	}
	pendingManual := f
	pendingManual.Diff.ChangedFiles = []string{"internal/plain/a.go"}
	pendingManual.Reviews = []SubmittedPRReview{{
		ID: "gh-pending-manual", ViewerDidAuthor: true, State: "PENDING",
		CommitOID: f.HeadSHA, URL: "https://gh/pm",
		Body: "**Round 3 review (Gemini)**\nDraft manual review",
	}}
	if d := DecidePR(now, pendingManual); d.Rounds.HighestCounted != 0 ||
		d.Rounds.NextRound[StepReview] != 1 ||
		len(d.Rounds.ManualRounds) != 0 {
		t.Fatalf("PENDING manual review must be ignored = %+v", d)
	}

	// 9. Non-ready Ask, Blocked and Legacy decisions.
	askPR := f
	askPR.Issue.Description = "no criteria"
	if d := DecidePR(now, askPR); d.Actions[0].Kind != workflow.ActionAsk {
		t.Fatalf("ask PR = %+v, want ActionAsk", d)
	}
	forkPR := f
	forkPR.Fork.Value = true
	if d := DecidePR(now, forkPR); d.Actions[0].Kind != workflow.ActionWait {
		t.Fatalf("fork PR = %+v, want ActionWait", d)
	}
	legacyPR := f
	legacyPR.Legacy = true
	if d := DecidePR(now, legacyPR); !d.Legacy || len(d.Actions) != 0 {
		t.Fatalf("legacy PR = %+v, want Legacy with no actions", d)
	}
}

func TestDecidePRToProjectLinesEarlyExitsAndAsk(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	t1 := t0.Add(2 * time.Minute)
	steps := PullRequestSteps()
	f := basePRFacts()
	c1 := workflow.Input{
		Head:   f.HeadSHA,
		Detail: "## Acceptance criteria\n\n- **AC1:** works.",
	}
	c2SHA := "cccccccccccccccccccccccccccccccccccccccc"
	completedC1 := []workflow.StepRun{{
		ID: "r1", Step: StepReview, Round: 1, Vendor: "gemini",
		Input: c1, State: workflow.RunCompleted, Verdict: "nothing must change",
		Started: t0, Ended: t0.Add(time.Minute), Link: "https://gh/r1",
	}}

	// 1. Old c1 completed + new head c2 with failed GitHub look -> hides c1.
	ghFailC2 := f
	ghFailC2.HeadSHA = c2SHA
	ghFailC2.GitHubLook = LookStatus{
		Current: false, Failure: "GitHub 503", Until: t1.Add(time.Minute),
	}
	ghFailC2.Runs = completedC1
	dec := DecidePR(t1, ghFailC2)
	got := workflow.ProjectLines(t1, steps, dec.Decision, ghFailC2.Runs, nil)
	if len(got) != 1 || got[0].Status != workflow.LineWaiting ||
		got[0].Verdict != "" || got[0].Reason != "GitHub 503" {
		t.Fatalf("failed GitHub on c2 = %+v (dec=%+v)", got, dec)
	}

	// 2. Old c1 completed + new head c2 with broken settings -> hides c1.
	badCfgC2 := f
	badCfgC2.HeadSHA = c2SHA
	badCfgC2.Settings = SettingsFact{
		Presence: workflow.Unavailable, Reason: "settings unreadable",
	}
	badCfgC2.Runs = completedC1
	dec = DecidePR(t1, badCfgC2)
	got = workflow.ProjectLines(t1, steps, dec.Decision, badCfgC2.Runs, nil)
	if len(got) != 1 || got[0].Status != workflow.LineBlocked ||
		got[0].Verdict != "" || got[0].Reason != "settings unreadable" {
		t.Fatalf("broken settings on c2 = %+v", got)
	}

	// 3. Old c1 completed + same head c1 with removed criteria (FactsAsk)
	// -> hides c1 verdict and shows blocked question to the maintainer.
	askC1 := f
	askC1.Issue.Description = "## Summary\nCriteria removed."
	askC1.Runs = completedC1
	dec = DecidePR(t1, askC1)
	got = workflow.ProjectLines(t1, steps, dec.Decision, askC1.Runs, nil)
	if len(got) != 1 || got[0].Status != workflow.LineBlocked ||
		got[0].Verdict != "" || got[0].Link != "" {
		t.Fatalf("FactsAsk must hide stale c1 verdict = %+v", got)
	}

	// 4. Old c1 completed + same head c1 with transient GitHub failure ->
	// keeps c1 verdict & link visible.
	ghFailC1 := f
	ghFailC1.GitHubLook = LookStatus{
		Current: false, Failure: "GitHub 503", Until: t1.Add(time.Minute),
	}
	ghFailC1.Runs = completedC1
	dec = DecidePR(t1, ghFailC1)
	got = workflow.ProjectLines(t1, steps, dec.Decision, ghFailC1.Runs, nil)
	if len(got) != 1 || got[0].Status != workflow.LineCompleted ||
		got[0].Verdict != "nothing must change" ||
		got[0].Link != "https://gh/r1" {
		t.Fatalf("transient GitHub on c1 must keep verdict = %+v", got)
	}

	// 5. Live RunRunning + FactsAsk -> keeps live running line visible.
	liveAsk := askC1
	liveAsk.Runs = []workflow.StepRun{{
		ID: "r2", Step: StepReview, Round: 2, Vendor: "gemini",
		Input: c1, State: workflow.RunRunning, Started: t0,
	}}
	dec = DecidePR(t1, liveAsk)
	got = workflow.ProjectLines(t1, steps, dec.Decision, liveAsk.Runs, nil)
	if len(got) != 1 || got[0].Status != workflow.LineRunning ||
		got[0].Round != 2 {
		t.Fatalf("live running + FactsAsk = %+v", got)
	}

	// 6. confirmedStaleStops during Linear outage -> HasInput is false.
	staleLinearDown := f
	staleLinearDown.HeadSHA = c2SHA
	staleLinearDown.LinearLook = LookStatus{Current: false, Failure: "502"}
	staleLinearDown.Runs = []workflow.StepRun{{
		ID: "r2", Step: StepReview, Round: 2, Vendor: "gemini",
		Input: c1, State: workflow.RunRunning, Started: t0,
	}}
	dec = DecidePR(t1, staleLinearDown)
	if dec.HasInput || len(dec.Actions) != 1 ||
		dec.Actions[0].Kind != workflow.ActionStop {
		t.Fatalf("confirmedStaleStops during Linear outage = %+v", dec)
	}
}
