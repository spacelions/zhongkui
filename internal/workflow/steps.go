// Package workflow holds zk's pure judging workflow rules: step models,
// evidence checks, criteria extraction, required-check matching, security
// triggers, round and open-finding reconciliation, step progression and
// display projection. It reads no files, starts no processes, makes no
// network calls and never reads the system clock.
package workflow

import (
	"strconv"
	"time"
)

// StepKind classifies a workflow step as a prerequisite check or a judgment.
type StepKind string

// Supported workflow step kinds.
const (
	StepCheck StepKind = "check"
	StepJudge StepKind = "judge"
)

// Canonical pull request workflow step and question names.
const (
	StepCI                 = "CI"
	StepReview             = "review"
	StepSecurityReview     = "security review"
	QuestionSecurityReview = "the security needs a review"
)

// ActionKind is the pure decision vocabulary returned by Next.
type ActionKind string

// Pure workflow actions produced by Next.
const (
	ActionNeed  ActionKind = "need"
	ActionStart ActionKind = "start"
	ActionStop  ActionKind = "stop"
	ActionWait  ActionKind = "wait"
	ActionAsk   ActionKind = "ask"
	ActionDone  ActionKind = "done"
)

// AnswerKind is the evaluated status of a check step or a step's question.
type AnswerKind string

// Possible evaluated answers for a check step or gating question.
const (
	AnswerYes  AnswerKind = "yes"
	AnswerNo   AnswerKind = "no"
	AnswerWait AnswerKind = "wait"
	AnswerNeed AnswerKind = "need"
	AnswerAsk  AnswerKind = "ask"
)

// RunState is the lifecycle state of one review attempt.
type RunState string

// Stored lifecycle states for a workflow run.
const (
	RunRunning   RunState = "running"
	RunPosting   RunState = "posting"
	RunCompleted RunState = "completed"
	RunFailed    RunState = "failed"
	RunCancelled RunState = "cancelled"
)

// Retry timing and failure limits for a single (step, input) pair.
const (
	FirstRetryDelay  = 5 * time.Minute
	SecondRetryDelay = 30 * time.Minute
	MaxFailedRuns    = 3
)

// Step defines one node in a pure workflow graph.
type Step struct {
	Name, Question string
	Kind           StepKind
	After          []string
}

// Answer is the pure evaluation of a check step or a step's gating question.
type Answer struct {
	Kind   AnswerKind
	Reason string
	Due    time.Time
}

// Action is one pure workflow decision for a step.
type Action struct {
	Kind                ActionKind
	Step, Reason, RunID string
	Due                 time.Time
}

// Input is the exact pull request input that a review run judges.
type Input struct {
	HeadSHA, Criteria string
}

// Key returns an unambiguous comparable string for Input, or "" when HeadSHA
// is empty.
func (i Input) Key() string {
	if i.HeadSHA == "" {
		return ""
	}
	return strconv.Itoa(len(i.HeadSHA)) + ":" + i.HeadSHA + ":" + i.Criteria
}

// StepRun is the domain-agnostic record of one attempt evaluated by Next.
type StepRun struct {
	ID, Step, Input string
	State           RunState
	Started, Ended  time.Time
	Reason          string
}

// FindingItem is one must-change finding reported by a completed review.
type FindingItem struct {
	Number int
	Title  string
}

// FindingSettlement records whether a later completed review settled an
// earlier finding.
type FindingSettlement struct {
	Round, Number int
	Settled       bool
	Why           string
}

// ReviewRun is the stored record of one pull request review attempt.
type ReviewRun struct {
	ID, Role, Vendor string
	Round            int
	Input            Input
	State            RunState
	Started, Ended   time.Time
	Reason, Verdict  string
	FindingCount     int
	MustChange       []FindingItem
	Earlier          []FindingSettlement
	SecuritySignal   PrimarySecuritySignal
	SecurityReason   string
	Marker, Link     string
	PostRetryAt      time.Time
}

// StepRun converts a pull request review run into a generic StepRun for Next.
func (r ReviewRun) StepRun() StepRun {
	return StepRun{
		ID: r.ID, Step: r.Role, Input: r.Input.Key(),
		State: r.State, Started: r.Started, Ended: r.Ended, Reason: r.Reason,
	}
}

// PullRequestSteps returns the ordered pull request workflow steps:
// CI (check), review (judge after CI), and security review (judge after CI
// gated on QuestionSecurityReview).
func PullRequestSteps() []Step {
	return []Step{
		{Name: StepCI, Kind: StepCheck},
		{Name: StepReview, Kind: StepJudge, After: []string{StepCI}},
		{
			Name: StepSecurityReview, Kind: StepJudge,
			After: []string{StepCI}, Question: QuestionSecurityReview,
		},
	}
}

// PRDecision is the complete pure workflow decision for one pull request.
type PRDecision struct {
	Legacy, Ended, Skipped, HasInput bool
	Input                            Input
	Vendor, Model                    string
	Path                             ReviewPath
	Criteria                         Fact[CriteriaResult]
	Rounds                           RoundPlan
	Actions                          []Action
	WaitReason                       string
	WaitDue                          time.Time
}

// DecidePR translates pull request observations into inputs for Next and
// returns the complete pure decision for one pull request.
func DecidePR(now time.Time, facts PRFacts) PRDecision {
	steps, ev := PullRequestSteps(), EvaluateFacts(facts)
	if ev.Outcome == FactsEnded {
		stops := Next(steps, now, "", nil, toStepRuns(facts.Runs, nil))
		for i := range stops {
			stops[i].Reason = ev.Reason
		}
		return PRDecision{Ended: true, Actions: stops, WaitReason: ev.Reason}
	}
	if stops := confirmedStaleStops(steps, facts, ev); len(stops) > 0 {
		return PRDecision{
			Legacy: ev.Outcome == FactsLegacy, Input: ev.Input,
			HasInput: ev.Input.HeadSHA != "", Criteria: ev.Criteria,
			Vendor:  ev.Config.Roles.Acceptance.Vendor,
			Model:   ev.Config.Roles.Acceptance.Model,
			Actions: stops, WaitReason: stops[0].Reason,
		}
	}
	if ev.Outcome != FactsReady {
		return nonReadyDecision(ev)
	}
	return decideReadyPR(now, facts, steps, ev)
}

func confirmedStaleStops(
	steps []Step, facts PRFacts, ev FactsEvaluation,
) []Action {
	headOK := facts.GitHubLook.Current && facts.HeadSHA != ""
	critOK := ev.Criteria.Presence == Known
	var stops []Action
	for _, r := range facts.Runs {
		if r.State != RunRunning {
			continue
		}
		reason := ""
		if headOK && r.Input.HeadSHA != facts.HeadSHA {
			reason = "head commit changed"
		} else if critOK && r.Input.Criteria != ev.Criteria.Value.Text {
			reason = "acceptance criteria changed"
		}
		if reason != "" {
			stops = append(stops, Action{
				Kind: ActionStop, Step: r.Role, Reason: reason, RunID: r.ID,
			})
		}
	}
	sortStops(steps, stops)
	return stops
}

func nonReadyDecision(ev FactsEvaluation) PRDecision {
	dec := PRDecision{
		Legacy: ev.Outcome == FactsLegacy, Skipped: ev.Outcome == FactsOptOut,
		Vendor: ev.Config.Roles.Acceptance.Vendor,
		Model:  ev.Config.Roles.Acceptance.Model, Criteria: ev.Criteria,
		WaitReason: ev.Reason, WaitDue: ev.Due,
	}
	switch ev.Outcome {
	case FactsAsk:
		dec.Actions = []Action{act(ActionAsk, StepReview, ev.Reason)}
	case FactsWait, FactsBlocked:
		dec.Actions = []Action{{
			Kind: ActionWait, Step: StepReview, Reason: ev.Reason, Due: ev.Due,
		}}
	default:
	}
	return dec
}

func decideReadyPR(
	now time.Time, facts PRFacts, steps []Step, ev FactsEvaluation,
) PRDecision {
	dec := PRDecision{
		Input: ev.Input, HasInput: true, Criteria: ev.Criteria,
		Vendor: ev.Config.Roles.Acceptance.Vendor,
		Model:  ev.Config.Roles.Acceptance.Model,
	}
	if c := EvaluateChecks(facts.RequiredChecks, facts.CheckAttempts); !c.Passed {
		ans := map[string]Answer{StepCI: {Kind: AnswerWait, Reason: c.Reason}}
		dec.Actions = Next(
			steps, now, ev.Input.Key(), ans, toStepRuns(facts.Runs, nil),
		)
		dec.WaitReason = c.Reason
		return dec
	}
	diff, needAct, ok := RequireDiff(facts)
	if !ok {
		dec.Actions = []Action{needAct}
		dec.WaitReason, dec.WaitDue = needAct.Reason, needAct.Due
		return dec
	}
	dec.Path = ChooseReviewPath(ev.Config.Protected, diff.ChangedFiles)
	if dec.Path == PathSkip {
		dec.Skipped, dec.WaitReason = true, "unprotected documentation only"
		dec.Actions = []Action{act(ActionDone, StepReview, dec.WaitReason)}
		return dec
	}
	rounds := ReconcileRounds(ev.Input, true, facts.Runs, facts.Reviews)
	dec.Rounds = rounds
	secAns := EvaluateSecurityQuestion(SecurityQuestionInput{
		Path: dec.Path, Rule: ev.Config.Questions.SecurityReview,
		ChangedFiles: diff.ChangedFiles, AddedLines: diff.AddedLines,
		HasOpenSecurityItem: len(rounds.OpenFindings[StepSecurityReview]) > 0,
		PrimarySignal:       rounds.CurrentPrimarySignal,
		PrimaryReason:       rounds.CurrentPrimaryReason,
	})
	ans := map[string]Answer{
		StepCI: {Kind: AnswerYes}, QuestionSecurityReview: secAns,
	}
	dec.Actions = Next(
		steps, now, ev.Input.Key(), ans,
		toStepRuns(facts.Runs, rounds.ReconciledLinks),
	)
	return dec
}
