// This file decides whether a pull request is open for review before zk fetches
// any code from git. It ends work on closed, merged or unfollowed pull
// requests, holds back forks, legacy rows, truncated lists and broken settings,
// and asks for the git diff only after the cheap checks pass.

package workflow

import (
	"cmp"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/config"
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

// LookHealth summarizes whether a service poll holds a current successful
// answer or a failure with an optional wait deadline.
type LookHealth struct {
	Current bool
	Failure string
	Until   time.Time
}

// LinkedIssueFact holds the stored observation for the Linear issue named in a
// pull request title.
type LinkedIssueFact struct {
	Presence       Presence
	Ambiguous      bool
	Description    string
	TruncatedLists []string
	Reason         string
}

// DiffEvidence holds the pinned git comparison between main and a PR head.
type DiffEvidence struct {
	MainSHA      string
	HeadSHA      string
	MergeBase    string
	ChangedFiles []string
	AddedLines   []string
}

// PRFacts holds every pure observation needed to judge one pull request.
type PRFacts struct {
	Repository     string
	Number         int
	CreatedAt      time.Time
	Followed       bool
	State          string
	Removed        bool
	IsDraft        bool
	Title          string
	HeadSHA        string
	Legacy         bool
	GitHubLook     LookHealth
	LinearLook     LookHealth
	Fork           Fact[bool]
	MainSHA        string
	Settings       Fact[string]
	Rules          Presence
	RulesTruncated bool
	RulesReason    string
	RequiredChecks []RequiredCheck
	TruncatedLists []string
	CheckAttempts  []CheckAttempt
	Issue          LinkedIssueFact
	Diff           Fact[DiffEvidence]
	Reviews        []SubmittedReview
	Runs           []ReviewRun
}

// FactsOutcome classifies PR-level eligibility before expensive git fetches.
type FactsOutcome string

// Eligibility outcomes returned by EvaluateFacts.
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

// IsLegacy reports whether f comes from a legacy stored PR row that lacks main
// or rule metadata and must neither start work nor display review lines.
func IsLegacy(f PRFacts) bool {
	if f.Legacy || f.MainSHA == "" || f.Fork.Presence != Known {
		return true
	}
	return f.Rules != Known && !f.RulesTruncated && f.RulesReason == ""
}

// CheckEnded reports whether work on the pull request has ended because the
// repository is no longer followed or a current GitHub look confirmed closure,
// merge or removal. A failed GitHub read proves no closure.
func CheckEnded(f PRFacts) (bool, string) {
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

// EvaluateFacts checks PR eligibility, settings, rules and linked criteria
// before requesting any expensive diff or code fetch.
func EvaluateFacts(f PRFacts) FactsEvaluation {
	if ended, reason := CheckEnded(f); ended {
		return FactsEvaluation{Outcome: FactsEnded, Reason: reason}
	}
	if IsLegacy(f) {
		return FactsEvaluation{
			Outcome: FactsLegacy,
			Reason:  "legacy pull request row lacks main or rules metadata",
		}
	}
	ev := evaluateOpenFacts(f)
	if ev.Input.HeadSHA == "" {
		ev.Input.HeadSHA = f.HeadSHA
	}
	return ev
}

func evaluateOpenFacts(f PRFacts) FactsEvaluation {
	if !f.GitHubLook.Current {
		return FactsEvaluation{
			Outcome: FactsWait,
			Reason: cmp.Or(
				f.GitHubLook.Failure, "waiting for current GitHub poll",
			),
			Due: f.GitHubLook.Until,
		}
	}
	if f.State != "OPEN" {
		return FactsEvaluation{
			Outcome: FactsWait, Reason: "pull request state is unknown",
		}
	}
	if ev, stop := checkRepoFacts(f); stop {
		return ev
	}
	cfg, ev, stop := checkSettingsFacts(f)
	if stop {
		return ev
	}
	if f.HeadSHA == "" {
		return FactsEvaluation{
			Outcome: FactsWait, Reason: "pull request head commit is unknown",
		}
	}
	ref, crit, outcome := ResolveCriteria(f.Title, f.LinearLook, f.Issue)
	if outcome != FactsReady {
		return FactsEvaluation{
			Outcome: outcome, Reason: crit.Reason, Due: crit.Due,
			Config: cfg, IssueRef: ref, Criteria: crit,
		}
	}
	return FactsEvaluation{
		Outcome: FactsReady, Config: cfg, IssueRef: ref, Criteria: crit,
		Input: Input{HeadSHA: f.HeadSHA, Criteria: crit.Value.Text},
	}
}

func checkRepoFacts(f PRFacts) (FactsEvaluation, bool) {
	switch {
	case f.Fork.Value:
		return FactsEvaluation{
			Outcome: FactsBlocked, Reason: "pull request is from a fork",
		}, true
	case f.Settings.Presence == Absent:
		return FactsEvaluation{
			Outcome: FactsOptOut,
			Reason:  "repository has no .zhongkui/config.toml on main",
		}, true
	case f.RulesTruncated:
		return FactsEvaluation{
			Outcome: FactsBlocked, Reason: "GitHub truncated main rules",
		}, true
	case len(f.TruncatedLists) > 0:
		return FactsEvaluation{
			Outcome: FactsBlocked,
			Reason:  "GitHub truncated " + strings.Join(f.TruncatedLists, ", "),
		}, true
	case f.Rules != Known:
		return FactsEvaluation{
			Outcome: FactsBlocked,
			Reason: cmp.Or(
				f.RulesReason, "required checks on main are unknown",
			),
		}, true
	default:
		return FactsEvaluation{}, false
	}
}

func checkSettingsFacts(f PRFacts) (config.Config, FactsEvaluation, bool) {
	if f.Settings.Presence != Known {
		return config.Config{}, FactsEvaluation{
			Outcome: FactsBlocked,
			Reason: cmp.Or(
				f.Settings.Reason,
				".zhongkui/config.toml on main is unreadable",
			),
		}, true
	}
	cfg, err := config.Parse([]byte(f.Settings.Value), f.MainSHA)
	if err != nil {
		return config.Config{}, FactsEvaluation{
			Outcome: FactsBlocked, Reason: err.Error(),
		}, true
	}
	if cfg.Roles == (config.Roles{}) {
		return config.Config{}, FactsEvaluation{
			Outcome: FactsOptOut,
			Reason:  "repository has no roles configured on main",
		}, true
	}
	if cfg.Roles.Acceptance.Vendor == "" {
		return config.Config{}, FactsEvaluation{
			Outcome: FactsBlocked,
			Reason:  "roles.acceptance is not configured on main",
		}, true
	}
	return cfg, FactsEvaluation{}, false
}

// RequireDiff validates that pinned diff evidence matches main and head, or
// returns the Need or Wait action to obtain or retry it. Call only after cheap
// facts and required checks pass.
func RequireDiff(f PRFacts) (DiffEvidence, Action, bool) {
	if f.Diff.Presence == Known &&
		f.Diff.Value.MainSHA == f.MainSHA &&
		f.Diff.Value.HeadSHA == f.HeadSHA {
		return f.Diff.Value, Action{}, true
	}
	if f.Diff.Presence == Unavailable {
		return DiffEvidence{}, Action{
			Kind: ActionWait, Step: StepReview,
			Reason: cmp.Or(
				f.Diff.Reason, "git diff fetch failed; waiting to retry",
			),
			Due: f.Diff.Due,
		}, false
	}
	return DiffEvidence{}, Action{
		Kind: ActionNeed, Step: StepReview,
		Reason: "need diff at pinned commits",
	}, false
}
