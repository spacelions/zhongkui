// Package assemble parses pull request and issue facts, evaluates required
// checks and change scopes, reconciles review rounds, projects review display
// lines, and wires pull request steps into internal/workflow with zero I/O.
//
// prfacts.go holds fact presence, comparable PR inputs, and eligibility checks
// that run before fetching git diffs.
package assemble

import (
	"cmp"
	"strconv"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/workflow"
)

// Presence distinguishes a known fact from confirmed absence or unavailable
// evidence.
type Presence string

const (
	// Known means the observation succeeded and Value is authoritative.
	Known Presence = "known"
	// Absent means the observation confirmed the fact does not exist.
	Absent Presence = "absent"
	// Unavailable means the fact was not read, failed or is incomplete.
	Unavailable Presence = "unavailable"
)

// Fact pairs a typed value with whether it is known, absent or unavailable.
type Fact[T any] struct {
	Presence Presence
	Value    T
	Reason   string
	Due      time.Time
}

// Input identifies the exact PR head commit and criteria text judged by a run.
type Input struct {
	Head, Detail string
}

// Key returns an unambiguous comparable string for Input, or "" when Head is
// empty.
func (i Input) Key() string {
	if i.Head == "" {
		return ""
	}
	return strconv.Itoa(len(i.Head)) + ":" + i.Head + ":" + i.Detail
}

// LookStatus summarizes whether a service poll holds a current successful
// answer or a failure with an optional wait deadline.
type LookStatus struct {
	Current bool
	Failure string
	Until   time.Time
}

// SettingsFact holds the stored observation of .zhongkui/config.toml on main.
type SettingsFact struct {
	Presence        Presence
	Content, Reason string
}

// LinkedIssueFact holds the stored observation for the Linear issue named in a
// pull request title.
type LinkedIssueFact struct {
	Presence            Presence
	Ambiguous           bool
	Description, Reason string
	TruncatedLists      []string
}

// DiffFact holds the pinned git comparison between main and a PR head.
type DiffFact struct {
	Presence                            Presence
	MainSHA, HeadSHA, MergeBase, Reason string
	ChangedFiles, AddedLines            []string
	Due                                 time.Time
}

// PRFacts holds every pure observation needed to judge one pull request.
type PRFacts struct {
	Repository, State, Title, HeadSHA, MainSHA, RulesReason string
	Number                                                  int
	CreatedAt                                               time.Time
	Followed, Removed, IsDraft, Legacy, RulesTruncated      bool
	GitHubLook, LinearLook                                  LookStatus
	Fork                                                    Fact[bool]
	Settings                                                SettingsFact
	Rules                                                   Presence
	RequiredChecks                                          []RequiredCheck
	TruncatedLists                                          []string
	CheckAttempts                                           []Attempt
	Issue                                                   LinkedIssueFact
	Diff                                                    DiffFact
	Reviews                                                 []SubmittedReview
	Runs                                                    []ReviewRun
}

// FactsOutcome classifies PR-level eligibility before expensive git fetches.
type FactsOutcome string

// Eligibility outcomes returned by EvaluatePRFacts.
const (
	FactsReady   FactsOutcome = "ready"
	FactsEnded   FactsOutcome = "ended"
	FactsLegacy  FactsOutcome = "legacy"
	FactsOptOut  FactsOutcome = "opt_out"
	FactsBlocked FactsOutcome = "blocked"
	FactsWait    FactsOutcome = "wait"
	FactsAsk     FactsOutcome = "ask"
)

// FactsEvaluation is the result of checking all cheap PR-level facts.
type FactsEvaluation struct {
	Outcome  FactsOutcome
	Reason   string
	Due      time.Time
	Config   config.Config
	IssueRef IssueRef
	Criteria Fact[CriteriaResult]
	Input    Input
}

func factsResult(out FactsOutcome, reason string) FactsEvaluation {
	return FactsEvaluation{Outcome: out, Reason: reason}
}

// IsLegacyPR reports whether f comes from a legacy stored PR row lacking main
// or rule metadata that must neither start work nor display review lines.
func IsLegacyPR(f PRFacts) bool {
	if f.Legacy || f.MainSHA == "" || f.Fork.Presence != Known {
		return true
	}
	return f.Rules != Known && !f.RulesTruncated && f.RulesReason == ""
}

// CheckPREnded reports whether work on the pull request has ended because the
// repository is no longer followed or a current GitHub look confirmed closure,
// merge or removal. A failed GitHub read proves no closure.
func CheckPREnded(f PRFacts) (bool, string) {
	if !f.Followed {
		return true, "repository is no longer followed"
	}
	if !f.GitHubLook.Current {
		return false, ""
	}
	switch {
	case f.Removed:
		return true, "pull request was removed"
	case f.State == "MERGED":
		return true, "pull request is merged"
	case f.State == "CLOSED":
		return true, "pull request is closed"
	default:
		return false, ""
	}
}

// EvaluatePRFacts checks PR eligibility, settings, rules and linked criteria
// before requesting a diff. Non-ended, non-legacy exits keep f.HeadSHA so
// display projection hides stale verdicts on a known new commit.
func EvaluatePRFacts(f PRFacts) FactsEvaluation {
	if ended, reason := CheckPREnded(f); ended {
		return factsResult(FactsEnded, reason)
	}
	if IsLegacyPR(f) {
		return factsResult(FactsLegacy,
			"legacy pull request row lacks main or rules metadata")
	}
	ev := evaluateOpenPRFacts(f)
	if ev.Input.Head == "" {
		ev.Input.Head = f.HeadSHA
	}
	return ev
}

func evaluateOpenPRFacts(f PRFacts) FactsEvaluation {
	if !f.GitHubLook.Current {
		return FactsEvaluation{
			Outcome: FactsWait, Due: f.GitHubLook.Until,
			Reason: cmp.Or(f.GitHubLook.Failure, "waiting for current GitHub poll"),
		}
	}
	if f.State != "OPEN" {
		return factsResult(FactsWait, "pull request state is unknown")
	}
	if ev, stop := checkPRRepoFacts(f); stop {
		return ev
	}
	cfg, ev, stop := checkPRSettings(f)
	if stop {
		return ev
	}
	if f.HeadSHA == "" {
		return factsResult(FactsWait, "pull request head commit is unknown")
	}
	ref, crit, outcome := ResolvePRCriteria(f.Title, f.LinearLook, f.Issue)
	if outcome != FactsReady {
		return FactsEvaluation{
			Outcome: outcome, Reason: crit.Reason, Due: crit.Due,
			Config: cfg, IssueRef: ref, Criteria: crit,
		}
	}
	return FactsEvaluation{
		Outcome: FactsReady, Config: cfg, IssueRef: ref, Criteria: crit,
		Input: Input{Head: f.HeadSHA, Detail: crit.Value.Text},
	}
}

func checkPRRepoFacts(f PRFacts) (FactsEvaluation, bool) {
	switch {
	case f.Fork.Value:
		return factsResult(FactsBlocked, "pull request is from a fork"), true
	case f.Settings.Presence == Absent:
		return factsResult(FactsOptOut,
			"repository has no .zhongkui/config.toml on main"), true
	case f.RulesTruncated:
		return factsResult(FactsBlocked, "GitHub truncated main rules"), true
	case len(f.TruncatedLists) > 0:
		msg := "GitHub truncated " + strings.Join(f.TruncatedLists, ", ")
		return factsResult(FactsBlocked, msg), true
	case f.Rules != Known:
		msg := cmp.Or(f.RulesReason, "required checks on main are unknown")
		return factsResult(FactsBlocked, msg), true
	default:
		return FactsEvaluation{}, false
	}
}

func checkPRSettings(f PRFacts) (config.Config, FactsEvaluation, bool) {
	if f.Settings.Presence != Known {
		msg := cmp.Or(
			f.Settings.Reason, ".zhongkui/config.toml on main is unreadable",
		)
		return config.Config{}, factsResult(FactsBlocked, msg), true
	}
	cfg, err := config.Parse([]byte(f.Settings.Content), f.MainSHA)
	if err != nil {
		return config.Config{}, factsResult(FactsBlocked, err.Error()), true
	}
	if cfg.Roles == (config.Roles{}) {
		return config.Config{}, factsResult(FactsOptOut,
			"repository has no roles configured on main"), true
	}
	if cfg.Roles.Acceptance.Vendor == "" {
		return config.Config{}, factsResult(FactsBlocked,
			"roles.acceptance is not configured on main"), true
	}
	return cfg, FactsEvaluation{}, false
}

// RequirePRDiff validates that pinned diff evidence matches main and head, or
// returns the Need or Wait action to obtain or retry it. Call only after cheap
// facts and required checks pass.
func RequirePRDiff(f PRFacts) (DiffFact, workflow.Action, bool) {
	if f.Diff.Presence == Known &&
		f.Diff.MainSHA == f.MainSHA && f.Diff.HeadSHA == f.HeadSHA {
		return f.Diff, workflow.Action{}, true
	}
	if f.Diff.Presence == Unavailable {
		msg := cmp.Or(f.Diff.Reason, "git diff fetch failed; waiting to retry")
		return DiffFact{}, workflow.Action{
			Kind: workflow.ActionWait, Step: StepReview,
			Reason: msg, Due: f.Diff.Due,
		}, false
	}
	return DiffFact{}, workflow.Action{
		Kind: workflow.ActionNeed, Step: StepReview,
		Reason: "need diff at pinned commits",
	}, false
}
