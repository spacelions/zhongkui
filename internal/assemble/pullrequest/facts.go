// Package pullrequest turns pull request observations into workflow steps,
// round plans and decisions on top of internal/workflow, internal/check and
// internal/assemble/issue with zero I/O.
//
// facts.go checks pull request eligibility, resolves linked issue criteria,
// and validates pinned diff evidence before fetching code from git.
package pullrequest

import (
	"cmp"
	"strconv"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/assemble"
	"github.com/spacelions/zhongkui/internal/assemble/issue"
	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/workflow"
)

// Input identifies the exact head commit and criteria text judged by a run.
type Input struct{ Head, Detail string }

// Key returns an unambiguous comparable string for Input, or "" when Head is
// empty.
func (i Input) Key() string {
	if i.Head == "" {
		return ""
	}
	return strconv.Itoa(len(i.Head)) + ":" + i.Head + ":" + i.Detail
}

// PollHealth summarizes whether a service poll holds a current successful
// answer or a failure with an optional wait deadline. Service is what people
// call the service, as the room behind its door names it.
type PollHealth struct {
	Service string
	Current bool
	Failure string
	Until   time.Time
}

// SettingsFact holds the stored observation of .zhongkui/config.toml on main.
type SettingsFact struct {
	Presence        assemble.Presence
	Content, Reason string
}

// LinkedIssueFact holds the stored observation for the tracker's issue named
// in a pull request title.
type LinkedIssueFact struct {
	Presence            assemble.Presence
	Ambiguous           bool
	Description, Reason string
	TruncatedLists      []string
}

// DiffFact holds the pinned git comparison between main and a head commit.
type DiffFact struct {
	Presence                 assemble.Presence
	MainSHA, HeadSHA, Reason string
	ChangedFiles, AddedLines []string
	Due                      time.Time
}

// Facts holds every pure observation needed to judge one pull request.
type Facts struct {
	Repository, Title, HeadSHA, MainSHA, RulesReason string
	Number                                           int
	CreatedAt                                        time.Time
	Followed, Removed, Legacy, RulesTruncated        bool
	ForgePoll, TrackerPoll                           PollHealth
	Fork                                             assemble.Fact[bool]
	Settings                                         SettingsFact
	Rules                                            assemble.Presence
	TruncatedLists                                   []string
	Issue                                            LinkedIssueFact
	Diff                                             DiffFact
	Runs                                             []ReviewRun

	// State, RequiredChecks, how each check that main requires stands, and
	// Reviews are the pull request's, as the forge hands them over.
	State          forge.PullRequestState
	RequiredChecks []forge.RequiredCheckOutcome
	Reviews        []forge.Review
}

// FactsOutcome classifies pull request eligibility before expensive git
// fetches.
type FactsOutcome string

// Eligibility outcomes returned by BuildFacts.
const (
	FactsReady   FactsOutcome = "ready"
	FactsEnded   FactsOutcome = "ended"
	FactsLegacy  FactsOutcome = "legacy"
	FactsOptOut  FactsOutcome = "opt_out"
	FactsBlocked FactsOutcome = "blocked"
	FactsWait    FactsOutcome = "wait"
	FactsAsk     FactsOutcome = "ask"
)

// FactsEvaluation is the result of checking all cheap pull request facts.
type FactsEvaluation struct {
	Outcome  FactsOutcome
	Reason   string
	Due      time.Time
	Config   config.Config
	IssueRef IssueRef
	Criteria assemble.Fact[issue.CriteriaResult]
	Input    Input
}

func factsResult(out FactsOutcome, reason string) FactsEvaluation {
	return FactsEvaluation{Outcome: out, Reason: reason}
}

// IsLegacy reports whether f comes from a legacy stored pull request row
// lacking main or rule metadata that must neither start work nor display
// review lines.
func IsLegacy(f Facts) bool {
	if f.Legacy || f.MainSHA == "" || f.Fork.Presence != assemble.Known {
		return true
	}
	return f.Rules != assemble.Known && !f.RulesTruncated && f.RulesReason == ""
}

// CheckEnded reports whether work on the pull request has ended because the
// repository is unfollowed or a current poll of the forge confirmed closure,
// merge or removal.
func CheckEnded(f Facts) (bool, string) {
	if !f.Followed {
		return true, "repository is no longer followed"
	}
	if !f.ForgePoll.Current {
		return false, ""
	}
	switch {
	case f.Removed:
		return true, "pull request was removed"
	case f.State == forge.PullRequestMerged:
		return true, "pull request is merged"
	case f.State == forge.PullRequestClosed:
		return true, "pull request is closed"
	default:
		return false, ""
	}
}

// BuildFacts checks pull request eligibility, settings, rules and linked
// criteria before requesting a diff. Non-ended, non-legacy exits carry
// f.HeadSHA so downstream callers hide stale verdicts as soon as a new head
// commit is known.
func BuildFacts(f Facts) FactsEvaluation {
	if ended, reason := CheckEnded(f); ended {
		return factsResult(FactsEnded, reason)
	}
	if IsLegacy(f) {
		return factsResult(FactsLegacy,
			"legacy pull request row lacks main or rules metadata")
	}
	ev := evaluateOpenFacts(f)
	if ev.Input.Head == "" {
		ev.Input.Head = f.HeadSHA
	}
	return ev
}

func evaluateOpenFacts(f Facts) FactsEvaluation {
	if !f.ForgePoll.Current {
		return FactsEvaluation{
			Outcome: FactsWait, Due: f.ForgePoll.Until,
			Reason: cmp.Or(f.ForgePoll.Failure,
				"waiting for current "+f.ForgePoll.Service+" poll"),
		}
	}
	if f.State != forge.PullRequestOpen {
		return factsResult(FactsWait, "pull request state is unknown")
	}
	if ev, stop := checkRepoFacts(f); stop {
		return ev
	}
	cfg, ev, stop := checkSettings(f)
	if stop {
		return ev
	}
	if f.HeadSHA == "" {
		return factsResult(FactsWait, "pull request head commit is unknown")
	}
	ref, crit, outcome := ResolveCriteria(f.Title, f.TrackerPoll, f.Issue)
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

func checkRepoFacts(f Facts) (FactsEvaluation, bool) {
	switch {
	case f.Fork.Value:
		return factsResult(FactsBlocked, "pull request is from a fork"), true
	case f.Settings.Presence == assemble.Absent:
		return factsResult(FactsOptOut,
			"repository has no .zhongkui/config.toml on main"), true
	case f.RulesTruncated:
		msg := f.ForgePoll.Service + " truncated main rules"
		return factsResult(FactsBlocked, msg), true
	case len(f.TruncatedLists) > 0:
		msg := f.ForgePoll.Service + " truncated " +
			strings.Join(f.TruncatedLists, ", ")
		return factsResult(FactsBlocked, msg), true
	case f.Rules != assemble.Known:
		msg := cmp.Or(f.RulesReason, "required checks on main are unknown")
		return factsResult(FactsBlocked, msg), true
	default:
		return FactsEvaluation{}, false
	}
}

func checkSettings(f Facts) (config.Config, FactsEvaluation, bool) {
	if f.Settings.Presence != assemble.Known {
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

// RequireDiff validates that pinned diff evidence matches main and head, or
// returns Need or Wait. A failed fetch whose recorded main or head commit no
// longer matches is treated as missing so old backoff never blocks a new head.
func RequireDiff(f Facts) (DiffFact, workflow.Action, bool) {
	if f.Diff.Presence == assemble.Known &&
		f.Diff.MainSHA == f.MainSHA && f.Diff.HeadSHA == f.HeadSHA {
		return f.Diff, workflow.Action{}, true
	}
	staleUnavailable := (f.Diff.HeadSHA != "" && f.Diff.HeadSHA != f.HeadSHA) ||
		(f.Diff.MainSHA != "" && f.Diff.MainSHA != f.MainSHA)
	if f.Diff.Presence == assemble.Unavailable && !staleUnavailable {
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
