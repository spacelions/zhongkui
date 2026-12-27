// prdecide.go defines the pull request review step list — CI first, then
// review and, when needed, security review — and maps a pull request's facts
// and GitHub reviews into the generic workflow engine to produce one decision.

package assemble

import (
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/check"
	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/workflow"
)

// Canonical pull request workflow step and question names.
const (
	StepCI                 = "CI"
	StepReview             = "review"
	StepSecurityReview     = "security review"
	QuestionSecurityReview = "the security needs a review"
)

var submittedReviewStates = []string{
	"APPROVED", "CHANGES_REQUESTED", "COMMENTED", "DISMISSED",
}

// PullRequestSteps returns the ordered pull request workflow steps:
// CI (check), review (judge after CI), and security review (judge after CI
// gated on QuestionSecurityReview).
func PullRequestSteps() []workflow.Step {
	return []workflow.Step{
		{Name: StepCI, Kind: workflow.StepCheck},
		{Name: StepReview, Kind: workflow.StepJudge, After: []string{StepCI}},
		{
			Name: StepSecurityReview, Kind: workflow.StepJudge,
			After: []string{StepCI}, Question: QuestionSecurityReview,
		},
	}
}

// SubmittedPRReview is one submitted GitHub pull request review inspected
// during round and delivery reconciliation.
type SubmittedPRReview struct {
	ID, Author, State, Body, CommitOID, URL string
	ViewerDidAuthor                         bool
	SubmittedAt                             time.Time
}

// SecurityQuestionInput holds the facts that answer QuestionSecurityReview.
type SecurityQuestionInput struct {
	Path                check.ChangeScope
	Rule                *config.Question
	ChangedFiles        []string
	AddedLines          []string
	HasOpenSecurityItem bool
	PrimarySignal       workflow.StepSignal
	PrimaryReason       string
}

// PRDecision is the complete pure workflow decision for one pull request.
type PRDecision struct {
	workflow.Decision
	Path     check.ChangeScope
	Criteria workflow.Fact[check.CriteriaResult]
}

// EvaluateSecurityQuestion answers "the security needs a review" as an OR of
// mechanical path/added-line matches (full path only when configured), an
// earlier still-open security finding, or a current primary review answer of
// yes or unsure. A negative primary answer never undoes a mechanical match or
// an open security finding.
func EvaluateSecurityQuestion(in SecurityQuestionInput) workflow.Answer {
	if in.Path == check.ScopeSkip {
		return workflow.Answer{
			Kind:   workflow.AnswerNo,
			Reason: "unprotected documentation only",
		}
	}
	var reasons []string
	if in.Path == check.ScopeFull && in.Rule != nil {
		for _, rule := range in.Rule.YesIf {
			if why, ok := check.QuestionRuleMatch(
				rule, in.ChangedFiles, in.AddedLines,
			); ok {
				reasons = append(reasons, why)
			}
		}
	}
	if in.HasOpenSecurityItem {
		reasons = append(reasons,
			"earlier security review still has an open must-change item",
		)
	}
	if in.PrimarySignal == workflow.SignalYes ||
		in.PrimarySignal == workflow.SignalUnsure {
		reasons = append(reasons, primarySecurityReason(
			in.PrimarySignal, in.PrimaryReason,
		))
	}
	if len(reasons) > 0 {
		return workflow.Answer{
			Kind:   workflow.AnswerYes,
			Reason: strings.Join(reasons, "; "),
		}
	}
	if in.PrimarySignal == workflow.SignalNo {
		return workflow.Answer{
			Kind:   workflow.AnswerNo,
			Reason: "no security trigger and review answered no",
		}
	}
	return workflow.Answer{
		Kind:   workflow.AnswerWait,
		Reason: "waiting for review to answer whether security review is needed",
	}
}

func primarySecurityReason(signal workflow.StepSignal, why string) string {
	if trimmed := strings.TrimSpace(why); trimmed != "" {
		return "review answered " + string(signal) + ": " + trimmed
	}
	return "review answered " + string(signal)
}

func toSubmittedReplies(
	reviews []SubmittedPRReview,
) []workflow.SubmittedReply {
	out := make([]workflow.SubmittedReply, len(reviews))
	for i, r := range reviews {
		out[i] = workflow.SubmittedReply{
			AuthorOwned: r.ViewerDidAuthor,
			Body:        r.Body,
			Link:        r.URL,
			Active: slices.Contains(
				submittedReviewStates, strings.ToUpper(r.State),
			),
			TargetHead: r.CommitOID,
			CreatedAt:  r.SubmittedAt,
		}
	}
	return out
}

// DecidePR translates pull request observations into inputs for workflow.Next
// and returns the complete pure decision for one pull request.
func DecidePR(now time.Time, facts PRFacts) PRDecision {
	steps, ev := PullRequestSteps(), EvaluatePRFacts(facts)
	if ev.Outcome == FactsEnded {
		stops := workflow.Next(steps, now, workflow.Input{}, nil, facts.Runs)
		for i := range stops {
			stops[i].Reason = ev.Reason
		}
		return PRDecision{
			Ended: true, Actions: stops, WaitReason: ev.Reason,
		}
	}
	if stops := confirmedStaleStops(steps, facts, ev); len(stops) > 0 {
		return PRDecision{
			Legacy: ev.Outcome == FactsLegacy, Input: ev.Input,
			HasInput: ev.Outcome == FactsReady,
			Vendor:   ev.Config.Roles.Acceptance.Vendor,
			Model:    ev.Config.Roles.Acceptance.Model,
			Actions:  stops, WaitReason: stops[0].Reason,
			Criteria: ev.Criteria,
		}
	}
	if ev.Outcome != FactsReady {
		return nonReadyPRDecision(ev)
	}
	return decideReadyPR(now, facts, steps, ev)
}

func confirmedStaleStops(
	steps []workflow.Step, facts PRFacts, ev FactsEvaluation,
) []workflow.Action {
	headOK := facts.GitHubLook.Current && facts.HeadSHA != ""
	critOK := ev.Criteria.Presence == workflow.Known
	var stops []workflow.Action
	for _, r := range facts.Runs {
		if r.State != workflow.RunRunning {
			continue
		}
		reason := ""
		if headOK && r.Input.Head != facts.HeadSHA {
			reason = "head commit changed"
		} else if critOK && r.Input.Detail != ev.Criteria.Value.Text {
			reason = "acceptance criteria changed"
		}
		if reason != "" {
			stops = append(stops, workflow.Action{
				Kind: workflow.ActionStop, Step: r.Step,
				Reason: reason, RunID: r.ID,
			})
		}
	}
	workflow.SortStops(steps, stops)
	return stops
}

func nonReadyPRDecision(ev FactsEvaluation) PRDecision {
	dec := PRDecision{
		Legacy: ev.Outcome == FactsLegacy, Skipped: ev.Outcome == FactsOptOut,
		Input: ev.Input, Vendor: ev.Config.Roles.Acceptance.Vendor,
		Model: ev.Config.Roles.Acceptance.Model, WaitReason: ev.Reason,
		WaitDue: ev.Due, Criteria: ev.Criteria,
	}
	switch ev.Outcome {
	case FactsAsk:
		dec.Actions = []workflow.Action{{
			Kind: workflow.ActionAsk, Step: StepReview, Reason: ev.Reason,
		}}
	case FactsWait, FactsBlocked:
		dec.Actions = []workflow.Action{{
			Kind: workflow.ActionWait, Step: StepReview,
			Reason: ev.Reason, Due: ev.Due,
		}}
	default:
	}
	return dec
}

func decideReadyPR(
	now time.Time, facts PRFacts, steps []workflow.Step, ev FactsEvaluation,
) PRDecision {
	dec := PRDecision{
		Input: ev.Input, HasInput: true,
		Vendor:   ev.Config.Roles.Acceptance.Vendor,
		Model:    ev.Config.Roles.Acceptance.Model,
		Criteria: ev.Criteria,
	}
	if c := check.EvaluateRequiredChecks(
		facts.RequiredChecks, facts.CheckAttempts,
	); !c.Passed {
		ans := map[string]workflow.Answer{
			StepCI: {Kind: workflow.AnswerWait, Reason: c.Reason},
		}
		dec.Actions = workflow.Next(steps, now, ev.Input, ans, facts.Runs)
		dec.WaitReason = c.Reason
		return dec
	}
	diff, needAct, ok := RequirePRDiff(facts)
	if !ok {
		dec.Actions = []workflow.Action{needAct}
		dec.WaitReason, dec.WaitDue = needAct.Reason, needAct.Due
		return dec
	}
	dec.Path = check.ClassifyChanges(ev.Config.Protected, diff.ChangedFiles)
	if dec.Path == check.ScopeSkip {
		dec.Skipped, dec.WaitReason = true, "unprotected documentation only"
		dec.Actions = []workflow.Action{{
			Kind: workflow.ActionDone, Step: StepReview, Reason: dec.WaitReason,
		}}
		return dec
	}
	dec.StepsReady = true
	rounds := workflow.ReconcileRounds(
		steps, ev.Input, check.ReceiptMarkerPrefix, true,
		facts.Runs, toSubmittedReplies(facts.Reviews),
	)
	dec.Rounds = rounds
	primary := rounds.Signals[StepReview]
	secAns := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path: dec.Path, Rule: ev.Config.Questions.SecurityReview,
		ChangedFiles: diff.ChangedFiles, AddedLines: diff.AddedLines,
		HasOpenSecurityItem: len(rounds.OpenFindings[StepSecurityReview]) > 0,
		PrimarySignal:       primary.Signal,
		PrimaryReason:       primary.Reason,
	})
	ans := map[string]workflow.Answer{
		StepCI: {Kind: workflow.AnswerYes}, QuestionSecurityReview: secAns,
	}
	dec.Actions = workflow.Next(
		steps, now, ev.Input, ans,
		workflow.ApplyReconciled(facts.Runs, rounds.ReconciledLinks),
	)
	return dec
}
