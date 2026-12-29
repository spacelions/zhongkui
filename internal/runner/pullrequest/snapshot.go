// Package pullrequest is the pull request runner under internal/runner: it
// watches the pull requests that zk stores, turns stored forge, tracker and
// git facts into review decisions, and writes them back to zk's database.
// It never starts an AI review or posts to the forge on its own.
//
// snapshot.go translates stored pull request snapshots and review runs into
// the pure facts evaluated by internal/assemble/pullrequest.
package pullrequest

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/assemble"
	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/polling"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker"
)

// pullRequestSnapshot is one pull request as a sweep read it, with zk's own
// state and the issues that it names.
type pullRequestSnapshot struct {
	State       store.State
	Standings   polling.Standings
	PullRequest forge.PullRequest
	Found       bool
	Issues      []tracker.Issue
}

// buildFacts translates a stored pull request snapshot, prior runs and
// optional cached diff into the pure facts evaluated by
// internal/assemble/pullrequest.
func buildFacts(
	branches forge.MainBranches,
	snap pullRequestSnapshot,
	repo string, number int, runs []store.Run,
	diff assemblepullrequest.DiffFact,
) assemblepullrequest.Facts {
	p := snap.PullRequest
	name := cmp.Or(p.Repository, repo)
	facts := assemblepullrequest.Facts{
		Repository: name, Number: number,
		Followed:    followsRepository(snap.State.Following, name),
		Removed:     !snap.Found || p.State == forge.PullRequestGone,
		ForgePoll:   pollHealth(snap.Standings.Forge),
		TrackerPoll: pollHealth(snap.Standings.Tracker),
		Diff:        diff,
		Runs:        toAssembleRuns(runs),
	}
	if snap.Found {
		facts.State, facts.Title = p.State, p.Title
		facts.HeadSHA, facts.CreatedAt = p.Head, p.CreatedAt
		facts.Fork = forkFact(p.Origin)
		facts.TruncatedLists = listNames(p.CutShort)
		facts.Reviews, facts.RequiredChecks = p.Reviews, p.RequiredChecks
		facts.Issue = buildLinkedIssue(p.Title, snap.Issues)
	}
	if branch := branches.Of(name); branch.SHA != "" {
		facts.MainSHA = branch.SHA
		facts.Settings = settingsFact(branch)
		applyRules(&facts, branch)
	}
	return facts
}

func toAssembleRuns(runs []store.Run) []assemblepullrequest.ReviewRun {
	if len(runs) == 0 {
		return nil
	}
	out := make([]assemblepullrequest.ReviewRun, 0, len(runs))
	for _, r := range runs {
		ar := assemblepullrequest.ReviewRun{
			ID: r.ID, Role: r.Role, Vendor: r.Vendor, Round: r.Round,
			Input: assemblepullrequest.Input{
				Head: r.HeadSHA, Detail: r.Criteria,
			},
			State:   assemblepullrequest.ReviewState(r.State),
			Started: r.StartedAt, Ended: r.EndedAt,
			Reason: r.Reason, Verdict: r.Verdict,
			Marker: r.Marker, Link: r.ReviewURL, PostRetryAt: r.NextPostAt,
		}
		applyResultJSON(&ar, r.ResultJSON)
		out = append(out, ar)
	}
	return out
}

func applyResultJSON(ar *assemblepullrequest.ReviewRun, raw string) {
	if raw == "" {
		return
	}
	var res form.Result
	if json.Unmarshal([]byte(raw), &res) != nil {
		return
	}
	ar.FindingCount = len(res.MustChange)
	ar.MustChange = res.MustChange
	ar.Earlier = res.Earlier
	if res.SecurityReview != nil {
		ar.SecuritySignal = assemblepullrequest.SecuritySignal(
			res.SecurityReview.Needed,
		)
		ar.SecurityReason = res.SecurityReview.Why
	}
}

func matchSnapIssues(title string, all []tracker.Issue) []tracker.Issue {
	ref := assemblepullrequest.ExtractIssueID(title)
	if ref.Kind != assemblepullrequest.IssueFound {
		return nil
	}
	var matched []tracker.Issue
	for _, i := range all {
		if strings.EqualFold(i.Identifier, ref.Identifier) {
			matched = append(matched, i)
		}
	}
	return matched
}

func followsRepository(following []store.Followed, repository string) bool {
	return slices.ContainsFunc(following, func(f store.Followed) bool {
		return strings.EqualFold(f.Repository, repository)
	})
}

// pollHealth is the judging part's reading of how s stands.
func pollHealth(s polling.Standing) assemblepullrequest.PollHealth {
	return assemblepullrequest.PollHealth{
		Service: s.Service, Current: s.Current, Failure: s.Failure,
		Until: s.Until,
	}
}

// listNames returns the names of lists, nil for none.
func listNames[L ~string](lists []L) []string {
	var names []string
	for _, l := range lists {
		names = append(names, string(l))
	}
	return names
}

func forkFact(origin forge.Origin) assemble.Fact[bool] {
	if origin == forge.OriginUnknown {
		return assemble.Fact[bool]{Presence: assemble.Absent}
	}
	return assemble.Fact[bool]{
		Presence: assemble.Known, Value: origin == forge.OriginFork,
	}
}

func settingsFact(
	branch forge.MainBranch,
) assemblepullrequest.SettingsFact {
	switch branch.Settings {
	case forge.SettingsPresent:
		return assemblepullrequest.SettingsFact{
			Presence: assemble.Known, Content: branch.SettingsText,
		}
	case forge.SettingsMissing:
		return assemblepullrequest.SettingsFact{Presence: assemble.Absent}
	case forge.SettingsUnreadable:
		return assemblepullrequest.SettingsFact{
			Presence: assemble.Unavailable,
			Reason:   ".zhongkui/config.toml on main is unreadable",
		}
	default:
		return assemblepullrequest.SettingsFact{
			Presence: assemble.Unavailable,
			Reason:   ".zhongkui/config.toml on main is unknown",
		}
	}
}

func applyRules(facts *assemblepullrequest.Facts, branch forge.MainBranch) {
	switch branch.Rules {
	case forge.RulesKnown:
		facts.Rules = assemble.Known
	case forge.RulesTruncated:
		facts.Rules, facts.RulesTruncated = assemble.Unavailable, true
	default:
		facts.Rules = assemble.Unavailable
		facts.RulesReason = "required checks on main could not be read"
	}
}

func buildLinkedIssue(
	title string, issues []tracker.Issue,
) assemblepullrequest.LinkedIssueFact {
	ref := assemblepullrequest.ExtractIssueID(title)
	if ref.Kind != assemblepullrequest.IssueFound {
		return assemblepullrequest.LinkedIssueFact{}
	}
	switch len(issues) {
	case 0:
		return assemblepullrequest.LinkedIssueFact{Presence: assemble.Absent}
	case 1:
		return assemblepullrequest.LinkedIssueFact{
			Presence: assemble.Known, Description: issues[0].Description,
			TruncatedLists: listNames(issues[0].CutShort),
		}
	default:
		return assemblepullrequest.LinkedIssueFact{
			Presence: assemble.Known, Ambiguous: true,
		}
	}
}
