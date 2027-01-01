package pullrequest

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"

	"github.com/spacelions/zhongkui/internal/assemble"
	"github.com/spacelions/zhongkui/internal/check/form"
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
		Path: ScopeSkip,
	}); ans.Kind != workflow.AnswerNo {
		t.Fatalf("ScopeSkip = %+v, want AnswerNo", ans)
	}

	ans := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:          ScopeFull,
		Rule:          scanRule,
		ChangedFiles:  []string{"internal/auth/key.go"},
		PrimarySignal: SignalNo,
	})
	if ans.Kind != workflow.AnswerYes ||
		!strings.Contains(ans.Reason, "internal/auth/key.go") {
		t.Fatalf("path match with 5a=no = %+v, want AnswerYes", ans)
	}

	noCaseMatch := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:         ScopeFull,
		Rule:         scanRule,
		ChangedFiles: []string{"internal/plain/a.go"},
		AddedLines:   []string{`import "OS/EXEC"`, `os.getenv("X")`},
	})
	if noCaseMatch.Kind != workflow.AnswerWait {
		t.Fatalf("wrong-case added lines = %+v, want AnswerWait", noCaseMatch)
	}

	lineMatch := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:         ScopeFull,
		Rule:         scanRule,
		ChangedFiles: []string{"internal/plain/a.go"},
		AddedLines:   []string{`cmd := os.Getenv("HOME")`},
	})
	if lineMatch.Kind != workflow.AnswerYes ||
		!strings.Contains(lineMatch.Reason, "os.Getenv") {
		t.Fatalf("added-line match = %+v, want AnswerYes", lineMatch)
	}

	openFinding := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:                ScopeFull,
		Rule:                nil,
		ChangedFiles:        []string{"internal/auth/key.go"},
		HasOpenSecurityItem: true,
		PrimarySignal:       SignalNo,
	})
	if openFinding.Kind != workflow.AnswerYes ||
		!strings.Contains(openFinding.Reason, "open must-change") {
		t.Fatalf("open finding with nil rule = %+v, want AnswerYes", openFinding)
	}

	escalatedUnsure := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:          ScopeFull,
		Rule:          nil,
		PrimarySignal: SignalUnsure,
		PrimaryReason: "touches shell quoting",
	})
	if escalatedUnsure.Kind != workflow.AnswerYes ||
		!strings.Contains(escalatedUnsure.Reason, "touches shell quoting") {
		t.Fatalf("5a unsure with nil rule = %+v, want AnswerYes",
			escalatedUnsure)
	}

	protDocWait := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path: ScopeProtectedDocs,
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
		Path:          ScopeProtectedDocs,
		PrimarySignal: SignalYes,
	})
	if protDocYes.Kind != workflow.AnswerYes ||
		!strings.Contains(protDocYes.Reason, "review answered yes") {
		t.Fatalf("protected doc 5a yes = %+v, want AnswerYes", protDocYes)
	}

	noneNo := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path:          ScopeFull,
		Rule:          scanRule,
		ChangedFiles:  []string{"internal/plain/a.go"},
		PrimarySignal: SignalNo,
	})
	if noneNo.Kind != workflow.AnswerNo {
		t.Fatalf("no trigger + 5a no = %+v, want AnswerNo", noneNo)
	}
}

func TestDecideWorkflowEndToEnd(t *testing.T) {
	now := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
	f := baseFacts()
	f.Settings.Content = validSettingsWithScanTOML
	f.RequiredChecks = []forge.RequiredCheckOutcome{
		mustOutcome(t, "Lint", forge.CheckPassed, "", false, false),
		mustOutcome(t, "Protected files", forge.CheckFailed, "", false, false),
	}

	dec := Decide(now, f)
	if len(dec.Actions) != 1 || dec.Actions[0].Kind != workflow.ActionNeed ||
		dec.StepsReady {
		t.Fatalf("missing diff = %+v, want ActionNeed", dec)
	}

	f.Diff = DiffFact{
		Presence: assemble.Known, MainSHA: f.MainSHA, HeadSHA: f.HeadSHA,
		ChangedFiles: []string{"internal/auth/key.go"},
	}
	dec = Decide(now, f)
	if dec.Path != ScopeFull || !dec.StepsReady ||
		len(dec.Actions) != 3 ||
		dec.Actions[1].Kind != workflow.ActionStart ||
		dec.Actions[1].Step != StepReview ||
		dec.Actions[2].Kind != workflow.ActionStart ||
		dec.Actions[2].Step != StepSecurityReview {
		t.Fatalf("auth pull request = %+v", dec)
	}

	docsPull := f
	docsPull.Diff.ChangedFiles = []string{"README.md"}
	if d := Decide(now, docsPull); !d.Skipped ||
		d.Path != ScopeSkip || d.Actions[0].Kind != workflow.ActionDone {
		t.Fatalf("docs pull request = %+v, want Skipped", d)
	}

	ciFail := f
	ciFail.RequiredChecks = []forge.RequiredCheckOutcome{
		mustOutcome(t, "Lint", forge.CheckFailed, "", false, false),
		mustOutcome(t, "Protected files", forge.CheckFailed, "", false, false),
	}
	ciFail.Diff = DiffFact{Presence: assemble.Absent}
	if d := Decide(now, ciFail); d.Actions[0].Kind != workflow.ActionWait ||
		d.StepsReady || !strings.Contains(d.WaitReason, "Lint") {
		t.Fatalf("CI fail = %+v, want Wait on Lint", d)
	}

	oldInput := Input{Head: "oldsha", Detail: dec.Input.Detail}
	headChanged := ciFail
	headChanged.Runs = []ReviewRun{{
		ID: "live-1", Role: StepReview, Round: 1, Input: oldInput,
		State: ReviewRunning, Started: now,
	}}
	if d := Decide(now, headChanged); len(d.Actions) != 1 ||
		d.Actions[0].Kind != workflow.ActionStop ||
		d.Actions[0].Reason != "head commit changed" {
		t.Fatalf("head change stop = %+v", d)
	}

	critChanged := f
	critChanged.Runs = []ReviewRun{
		{
			ID: "live-sec", Role: StepSecurityReview, Round: 1,
			Input: Input{Head: f.HeadSHA, Detail: "old criteria"},
			State: ReviewRunning, Started: now,
		},
		{
			ID: "live-rev", Role: StepReview, Round: 1,
			Input: Input{Head: f.HeadSHA, Detail: "old criteria"},
			State: ReviewRunning, Started: now,
		},
	}
	if d := Decide(now, critChanged); len(d.Actions) != 2 ||
		d.Actions[0].RunID != "live-rev" ||
		d.Actions[1].RunID != "live-sec" ||
		d.Actions[0].Reason != "acceptance criteria changed" {
		t.Fatalf("criteria change stops = %+v", d)
	}

	merged := f
	merged.State = forge.PullRequestMerged
	merged.Runs = []ReviewRun{{
		ID: "live-1", Role: StepReview, Round: 1, Input: dec.Input,
		State: ReviewRunning, Started: now,
	}}
	if d := Decide(now, merged); !d.Ended || len(d.Actions) != 1 ||
		d.Actions[0].Kind != workflow.ActionStop ||
		d.Actions[0].Reason != "pull request is merged" {
		t.Fatalf("merged pull request = %+v", d)
	}

	reconcilePull := f
	reconcilePull.Diff.ChangedFiles = []string{"internal/plain/a.go"}
	reconcilePull.Runs = []ReviewRun{{
		ID: "post-1", Role: StepReview, Round: 1, Input: dec.Input,
		State: ReviewPosting, Marker: "mk1",
		SecuritySignal: SignalYes, SecurityReason: "sensitive",
	}}
	reconcilePull.Reviews = []forge.Review{mustReview(t, forge.ReviewInput{
		ID: "gh1", Ours: true, StateText: "COMMENTED",
		Commit: f.HeadSHA, URL: "https://gh/1",
		Body: "**Round 1 review (Gemini)**\n" +
			form.ReceiptMarkerPrefix + "mk1 -->",
	})}
	if d := Decide(now, reconcilePull); d.Actions[1].Kind != workflow.ActionDone ||
		d.Actions[2].Kind != workflow.ActionStart {
		t.Fatalf("reconciled posting = %+v", d)
	}

	forgedReceipt := reconcilePull
	forgedReceipt.Reviews = []forge.Review{mustReview(t, forge.ReviewInput{
		ID: "gh-other", Ours: false, StateText: "COMMENTED",
		Commit: f.HeadSHA, URL: "https://gh/other",
		Body: "**Round 1 review (Gemini)**\n" +
			form.ReceiptMarkerPrefix + "mk1 -->",
	})}
	if d := Decide(now, forgedReceipt); len(d.Rounds.ReconciledLinks) != 0 ||
		d.Rounds.HighestCounted != 0 ||
		d.Actions[1].Kind != workflow.ActionWait ||
		d.Actions[2].Kind != workflow.ActionWait {
		t.Fatalf("non-author receipt must not reconcile = %+v", d)
	}

	pendingReceipt := reconcilePull
	pendingReceipt.Reviews = []forge.Review{mustReview(t, forge.ReviewInput{
		ID: "gh-pending", Ours: false, StateText: "PENDING",
		Commit: f.HeadSHA, URL: "https://gh/pending",
		Body: "**Round 1 review (Gemini)**\n" +
			form.ReceiptMarkerPrefix + "mk1 -->",
	})}
	if d := Decide(now, pendingReceipt); len(d.Rounds.ReconciledLinks) != 0 ||
		d.Rounds.HighestCounted != 0 ||
		d.Actions[1].Kind != workflow.ActionWait ||
		d.Actions[2].Kind != workflow.ActionWait {
		t.Fatalf("PENDING review with receipt must be ignored = %+v", d)
	}
	pendingManual := f
	pendingManual.Diff.ChangedFiles = []string{"internal/plain/a.go"}
	pendingManual.Reviews = []forge.Review{mustReview(t, forge.ReviewInput{
		ID: "gh-pending-manual", Ours: false, StateText: "PENDING",
		Commit: f.HeadSHA, URL: "https://gh/pm",
		Body: "**Round 3 review (Gemini)**\nDraft manual review",
	})}
	if d := Decide(now, pendingManual); d.Rounds.HighestCounted != 0 ||
		d.Rounds.NextRound[StepReview] != 1 ||
		len(d.Rounds.ManualRounds) != 0 {
		t.Fatalf("PENDING manual review must be ignored = %+v", d)
	}

	askPull := f
	askPull.Issue.Description = "no criteria"
	if d := Decide(now, askPull); d.Actions[0].Kind != workflow.ActionAsk {
		t.Fatalf("ask pull request = %+v, want ActionAsk", d)
	}
	forkPull := f
	forkPull.Fork.Value = true
	if d := Decide(now, forkPull); d.Actions[0].Kind != workflow.ActionWait {
		t.Fatalf("fork pull request = %+v, want ActionWait", d)
	}
	legacyPull := f
	legacyPull.Legacy = true
	if d := Decide(now, legacyPull); !d.Legacy || len(d.Actions) != 0 {
		t.Fatalf("legacy pull request = %+v, want Legacy with no actions", d)
	}
}

func TestDecideEarlyExitsAndAsk(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	t1 := t0.Add(2 * time.Minute)
	f := baseFacts()
	c1 := Input{
		Head:   f.HeadSHA,
		Detail: "## Acceptance criteria\n\n- **AC1:** works.",
	}
	c2SHA := "cccccccccccccccccccccccccccccccccccccccc"
	completedC1 := []ReviewRun{{
		ID: "r1", Role: StepReview, Round: 1, Vendor: "gemini",
		Input: c1, State: ReviewCompleted, Verdict: "nothing must change",
		Started: t0, Ended: t0.Add(time.Minute), Link: "https://gh/r1",
	}}

	ghFailC2 := f
	ghFailC2.HeadSHA = c2SHA
	ghFailC2.ForgePoll = PollHealth{
		Current: false, Failure: "GitHub 503", Until: t1.Add(time.Minute),
	}
	ghFailC2.Runs = completedC1
	dec := Decide(t1, ghFailC2)
	if dec.HasInput || dec.Input.Head != c2SHA ||
		len(dec.Actions) != 1 || dec.Actions[0].Kind != workflow.ActionWait ||
		dec.WaitReason != "GitHub 503" {
		t.Fatalf("failed GitHub on c2 = %+v", dec)
	}

	badCfgC2 := f
	badCfgC2.HeadSHA = c2SHA
	badCfgC2.Settings = SettingsFact{
		Presence: assemble.Unavailable, Reason: "settings unreadable",
	}
	badCfgC2.Runs = completedC1
	dec = Decide(t1, badCfgC2)
	if dec.HasInput || dec.Input.Head != c2SHA ||
		len(dec.Actions) != 1 || dec.Actions[0].Kind != workflow.ActionWait ||
		dec.WaitReason != "settings unreadable" {
		t.Fatalf("broken settings on c2 = %+v", dec)
	}

	askC1 := f
	askC1.Issue.Description = "## Summary\nCriteria removed."
	askC1.Runs = completedC1
	dec = Decide(t1, askC1)
	if dec.HasInput || dec.Input.Head != f.HeadSHA ||
		len(dec.Actions) != 1 || dec.Actions[0].Kind != workflow.ActionAsk {
		t.Fatalf("FactsAsk on c1 = %+v", dec)
	}

	ghFailC1 := f
	ghFailC1.ForgePoll = PollHealth{
		Current: false, Failure: "GitHub 503", Until: t1.Add(time.Minute),
	}
	ghFailC1.Runs = completedC1
	dec = Decide(t1, ghFailC1)
	if dec.HasInput || dec.Input.Head != f.HeadSHA ||
		len(dec.Actions) != 1 || dec.Actions[0].Kind != workflow.ActionWait {
		t.Fatalf("transient GitHub on c1 = %+v", dec)
	}

	staleLinearDown := f
	staleLinearDown.HeadSHA = c2SHA
	staleLinearDown.TrackerPoll = PollHealth{Current: false, Failure: "502"}
	staleLinearDown.Runs = []ReviewRun{{
		ID: "r2", Role: StepReview, Round: 2, Vendor: "gemini",
		Input: c1, State: ReviewRunning, Started: t0,
	}}
	dec = Decide(t1, staleLinearDown)
	if dec.HasInput || dec.Input.Head != c2SHA || len(dec.Actions) != 1 ||
		dec.Actions[0].Kind != workflow.ActionStop {
		t.Fatalf("confirmedStaleStops during Linear outage = %+v", dec)
	}
}

func TestDecideForcePushBackToEarlierInputFormAndSettlement(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	f := baseFacts()
	f.RequiredChecks = []forge.RequiredCheckOutcome{
		mustOutcome(t, "Lint", forge.CheckPassed, "", false, false),
		mustOutcome(t, "Protected files", forge.CheckPassed, "", false, false),
	}
	f.Diff = DiffFact{
		Presence: assemble.Known, MainSHA: f.MainSHA, HeadSHA: f.HeadSHA,
		ChangedFiles: []string{"internal/plain/a.go"},
	}
	criteriaText := "## Acceptance criteria\n\n- **AC1:** works."
	c1 := Input{Head: f.HeadSHA, Detail: criteriaText}
	c2 := Input{
		Head:   "cccccccccccccccccccccccccccccccccccccccc",
		Detail: criteriaText,
	}

	f.Runs = []ReviewRun{
		{
			ID: "rev-r1", Role: StepReview, Round: 1, Input: c1,
			State: ReviewCompleted, Started: t0, Ended: t0.Add(time.Minute),
			SecuritySignal: SignalNo,
		},
		{
			ID: "sec-r2", Role: StepSecurityReview, Round: 2, Input: c2,
			State: ReviewCompleted, Started: t0.Add(2 * time.Minute),
			Ended: t0.Add(3 * time.Minute),
			MustChange: []form.MustChange{
				{Number: 1, Title: "Unsafe token check"},
			},
		},
	}

	dec := Decide(t0.Add(4*time.Minute), f)
	wantOpen := []form.EarlierRef{{Round: 2, Number: 1}}
	if dec.Rounds.NextRound[StepSecurityReview] != 1 ||
		!slices.Equal(dec.Rounds.OpenFindings[StepSecurityReview], wantOpen) ||
		dec.Actions[1].Kind != workflow.ActionDone ||
		dec.Actions[2].Kind != workflow.ActionStart {
		t.Fatalf("force-push back to c1 = %+v", dec)
	}

	spec := form.Spec{
		Form:        form.SecurityReview,
		Version:     form.Version,
		Reviewer:    "Gemini",
		Round:       dec.Rounds.NextRound[StepSecurityReview],
		EarlierOpen: dec.Rounds.OpenFindings[StepSecurityReview],
	}
	if err := form.ValidateSpec(spec); err != nil {
		t.Fatalf("ValidateSpec(reused round 1) failed: %v", err)
	}
	rawForm := `{"form":"zk security review","version":1,` +
		`"verdict":"nothing must change","must_change":[],` +
		`"earlier":[{"round":2,"number":1,"settled":true,` +
		`"why":"Reverted change is absent on c1"}],` +
		`"text":"**Round 1 security review (Gemini)**\n` +
		`**Nothing must change**\nSettled."}`
	res, err := form.Validate(spec, []byte(rawForm))
	if err != nil {
		t.Fatalf("Validate(reused round 1) failed: %v", err)
	}

	f.Runs = append(f.Runs, ReviewRun{
		ID: "sec-r1", Role: StepSecurityReview, Round: 1, Input: c1,
		State: ReviewCompleted, Started: t0.Add(5 * time.Minute),
		Ended:   t0.Add(6 * time.Minute),
		Earlier: res.Earlier,
	})
	dec2 := Decide(t0.Add(7*time.Minute), f)
	if len(dec2.Rounds.OpenFindings[StepSecurityReview]) != 0 ||
		dec2.Actions[2].Kind != workflow.ActionDone {
		t.Fatalf("after round-1 settlement = %+v", dec2)
	}
}
