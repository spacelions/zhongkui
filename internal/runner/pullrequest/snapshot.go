// Package pullrequest is the pull request runner under internal/runner: it
// watches the pull requests that zk stores, turns stored GitHub, Linear and
// git facts into review decisions, and writes them back to zk's database.
// It never starts an AI review or posts to GitHub on its own.
//
// snapshot.go translates stored pull request snapshots and review runs into
// the pure facts evaluated by internal/assemble/pullrequest.
package pullrequest

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/assemble"
	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
)

// buildFacts translates a stored pull request snapshot, prior runs and
// optional cached diff into the pure facts evaluated by
// internal/assemble/pullrequest.
func buildFacts(
	pullRequests github.PullRequestsQuery,
	snap store.PullRequestSnapshot[linear.Issue, github.PullRequest],
	repo string, number int, runs []store.Run,
	diff assemblepullrequest.DiffFact,
) (assemblepullrequest.Facts, error) {
	p := snap.PullRequest
	name := cmp.Or(p.Repository, repo)
	started := snap.State.Service.Started
	facts := assemblepullrequest.Facts{
		Repository: name, Number: number,
		Followed:   followsRepository(snap.State.Following, name),
		Removed:    !snap.Found || p.State == "GONE",
		GitHubLook: lookHealth(snap.State.GitHub, snap.State.Following, started),
		LinearLook: lookHealth(snap.State.Linear, snap.State.Following, started),
		Diff:       diff,
		Runs:       toAssembleRuns(runs),
	}
	if snap.Found {
		facts.State, facts.Title = p.State, p.Title
		facts.HeadSHA, facts.CreatedAt = p.Head, p.CreatedAt
		facts.Fork = forkFact(p.Origin)
		facts.TruncatedLists = p.CutShort
		facts.CheckAttempts = buildAttempts(p)
		facts.Reviews = buildReviews(p)
		facts.Issue = buildLinkedIssue(p.Title, snap.Issues)
	}
	mainMeta, ok, err := pullRequests.Main(snap.State.GitHub, name)
	if err != nil {
		return assemblepullrequest.Facts{}, err
	}
	if ok && mainMeta.SHA != "" {
		facts.MainSHA = mainMeta.SHA
		facts.Settings = settingsFact(mainMeta)
		applyRules(&facts, mainMeta)
	}
	return facts, nil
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

func matchSnapIssues(title string, all []linear.Issue) []linear.Issue {
	ref := assemblepullrequest.ExtractIssueID(title)
	if ref.Kind != assemblepullrequest.IssueFound {
		return nil
	}
	var matched []linear.Issue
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

func lookHealth(
	look store.Look, following []store.Followed, started time.Time,
) assemblepullrequest.LookHealth {
	current := !started.IsZero() && look.Service.Equal(started) &&
		look.Failure == "" && !look.Answered.IsZero() &&
		slices.Equal(look.Following, following)
	return assemblepullrequest.LookHealth{
		Current: current, Failure: look.Failure, Until: look.Until,
	}
}

func forkFact(origin github.Origin) assemble.Fact[bool] {
	if origin == github.OriginUnknown {
		return assemble.Fact[bool]{Presence: assemble.Absent}
	}
	return assemble.Fact[bool]{
		Presence: assemble.Known, Value: origin == github.OriginFork,
	}
}

func settingsFact(
	main github.Main,
) assemblepullrequest.SettingsFact {
	switch main.Settings {
	case github.SettingsPresent:
		return assemblepullrequest.SettingsFact{
			Presence: assemble.Known, Content: main.SettingsText,
		}
	case github.SettingsMissing:
		return assemblepullrequest.SettingsFact{Presence: assemble.Absent}
	case github.SettingsUnreadable:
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

func applyRules(facts *assemblepullrequest.Facts, main github.Main) {
	switch main.Rules {
	case github.RulesKnown:
		facts.Rules = assemble.Known
		facts.RequiredChecks = make(
			[]assemblepullrequest.RequiredCheck, len(main.RequiredChecks),
		)
		for i, rc := range main.RequiredChecks {
			facts.RequiredChecks[i] = assemblepullrequest.RequiredCheck{
				Name: rc.Name, AppID: rc.AppID,
			}
		}
	case github.RulesTruncated:
		facts.Rules, facts.RulesTruncated = assemble.Unavailable, true
	default:
		facts.Rules = assemble.Unavailable
		facts.RulesReason = "required checks on main could not be read"
	}
}

func buildAttempts(p github.PullRequest) []assemblepullrequest.Attempt {
	if len(p.Commits) == 0 {
		return nil
	}
	commit := p.Commits[len(p.Commits)-1]
	if commit.Checks == nil ||
		(commit.SHA != "" && p.Head != "" && commit.SHA != p.Head) {
		return nil
	}
	out := make([]assemblepullrequest.Attempt, 0, len(commit.Checks))
	for _, c := range commit.Checks {
		switch {
		case c.Name == "":
		case c.Kind == github.CheckRun:
			out = append(out, assemblepullrequest.Attempt{
				Kind: assemblepullrequest.CheckRun, Name: c.Name,
				AppID: c.AppID, Status: c.Status,
				Conclusion: c.Conclusion, StartedAt: c.StartedAt,
				CompletedAt: c.CompletedAt, CreatedAt: c.CreatedAt,
				DatabaseID: c.DatabaseID,
			})
		default:
			out = append(out, assemblepullrequest.Attempt{
				Kind: assemblepullrequest.CheckStatus, Name: c.Name,
				State: c.State, CreatedAt: c.CreatedAt,
			})
		}
	}
	return out
}

func buildReviews(p github.PullRequest) []assemblepullrequest.SubmittedReview {
	out := make([]assemblepullrequest.SubmittedReview, 0, len(p.Reviews))
	for _, r := range p.Reviews {
		out = append(out, assemblepullrequest.SubmittedReview{
			ID: r.ID, State: r.State, Body: r.Body,
			CommitOID: r.Commit, URL: r.URL, ViewerDidAuthor: r.Ours,
		})
	}
	return out
}

func buildLinkedIssue(
	title string, issues []linear.Issue,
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
			TruncatedLists: issueTruncatedLists(issues[0]),
		}
	default:
		return assemblepullrequest.LinkedIssueFact{
			Presence: assemble.Known, Ambiguous: true,
		}
	}
}

func issueTruncatedLists(i linear.Issue) []string {
	var cut []string
	for _, check := range []struct {
		truncated bool
		name      string
	}{
		{i.StateHistory.PageInfo.HasPreviousPage, "state history"},
		{i.Relations.PageInfo.HasNextPage, "relations"},
		{i.InverseRelations.PageInfo.HasNextPage, "inverse relations"},
		{i.Attachments.PageInfo.HasNextPage, "attachments"},
		{i.Comments.PageInfo.HasNextPage, "comments"},
	} {
		if check.truncated {
			cut = append(cut, check.name)
		}
	}
	return cut
}
