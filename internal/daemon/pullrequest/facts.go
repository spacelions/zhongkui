// Package pullrequest watches the pull requests that zk stores and decides
// what reviews each one needs. It turns stored GitHub, Linear and git facts
// into review decisions and writes them back to zk's database; it never
// starts an AI review or posts to GitHub on its own.
package pullrequest

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/assemble"
	assemblepr "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
)

// buildFacts translates a stored pull request snapshot and optional cached
// diff into the pure facts evaluated by internal/assemble/pullrequest.
func buildFacts(
	snap store.PullRequestSnapshot[linear.Issue, github.PullRequest],
	repo string, number int, diff assemblepr.DiffFact,
) (assemblepr.Facts, error) {
	pr := snap.PullRequest
	name := cmp.Or(pr.Repository.NameWithOwner, repo)
	started := snap.State.Service.Started
	facts := assemblepr.Facts{
		Repository: name, Number: number,
		Followed:   followsRepository(snap.State.Following, name),
		Removed:    !snap.Found || pr.State == "GONE",
		GitHubLook: lookHealth(snap.State.GitHub, snap.State.Following, started),
		LinearLook: lookHealth(snap.State.Linear, snap.State.Following, started),
		Diff:       diff,
	}
	if snap.Found {
		facts.State, facts.Title = pr.State, pr.Title
		facts.HeadSHA, facts.CreatedAt = pr.HeadRefOID, pr.CreatedAt
		facts.Fork = forkFact(pr.IsCrossRepository)
		facts.TruncatedLists = pr.TruncatedLists()
		facts.CheckAttempts = buildAttempts(pr)
		facts.Reviews = buildReviews(pr)
		facts.Issue = buildLinkedIssue(pr.Title, snap.Issues)
	}
	raw := snap.State.GitHub.Main[strings.ToLower(name)]
	if err := applyMain(&facts, raw); err != nil {
		return assemblepr.Facts{}, err
	}
	return facts, nil
}

func followsRepository(following []store.Followed, repository string) bool {
	return slices.ContainsFunc(following, func(f store.Followed) bool {
		return strings.EqualFold(f.Repository, repository)
	})
}

func lookHealth(
	look store.Look, following []store.Followed, started time.Time,
) assemblepr.LookHealth {
	current := !started.IsZero() && look.Service.Equal(started) &&
		look.Failure == "" && !look.Answered.IsZero() &&
		slices.Equal(look.Following, following)
	return assemblepr.LookHealth{
		Current: current, Failure: look.Failure, Until: look.Until,
	}
}

func forkFact(cross *bool) assemble.Fact[bool] {
	if cross == nil {
		return assemble.Fact[bool]{Presence: assemble.Absent}
	}
	return assemble.Fact[bool]{Presence: assemble.Known, Value: *cross}
}

func applyMain(facts *assemblepr.Facts, raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	var main github.RepositoryMain
	if err := json.Unmarshal(raw, &main); err != nil {
		return fmt.Errorf(
			"decoding stored main metadata for %s: %w", facts.Repository, err,
		)
	}
	if main.SHA == "" {
		return nil
	}
	facts.MainSHA = main.SHA
	facts.Settings = settingsFact(main)
	applyRules(facts, main)
	return nil
}

func settingsFact(main github.RepositoryMain) assemblepr.SettingsFact {
	switch main.SettingsStatus {
	case github.SettingsPresent:
		return assemblepr.SettingsFact{
			Presence: assemble.Known, Content: main.SettingsText,
		}
	case github.SettingsMissing:
		return assemblepr.SettingsFact{Presence: assemble.Absent}
	case github.SettingsUnreadable:
		return assemblepr.SettingsFact{
			Presence: assemble.Unavailable,
			Reason:   ".zhongkui/config.toml on main is unreadable",
		}
	default:
		return assemblepr.SettingsFact{
			Presence: assemble.Unavailable,
			Reason:   ".zhongkui/config.toml on main is unknown",
		}
	}
}

func applyRules(facts *assemblepr.Facts, main github.RepositoryMain) {
	switch main.RulesStatus {
	case github.RulesKnown:
		facts.Rules = assemble.Known
		facts.RequiredChecks = make(
			[]assemblepr.RequiredCheck, len(main.RequiredChecks),
		)
		for i, rc := range main.RequiredChecks {
			facts.RequiredChecks[i] = assemblepr.RequiredCheck{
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

func buildAttempts(pr github.PullRequest) []assemblepr.Attempt {
	if len(pr.Commits.Nodes) == 0 {
		return nil
	}
	commit := pr.Commits.Nodes[len(pr.Commits.Nodes)-1].Commit
	if commit.StatusCheckRollup == nil ||
		(commit.OID != "" && pr.HeadRefOID != "" && commit.OID != pr.HeadRefOID) {
		return nil
	}
	nodes := commit.StatusCheckRollup.Contexts.Nodes
	out := make([]assemblepr.Attempt, 0, len(nodes))
	for _, c := range nodes {
		if c.Name != "" {
			out = append(out, assemblepr.Attempt{
				Kind: assemblepr.CheckRun, Name: c.Name,
				AppID: c.CheckSuite.App.DatabaseID, Status: c.Status,
				Conclusion: c.Conclusion, StartedAt: c.StartedAt,
				CompletedAt: c.CompletedAt, CreatedAt: c.CreatedAt,
				DatabaseID: c.DatabaseID,
			})
		} else if c.Context != "" {
			out = append(out, assemblepr.Attempt{
				Kind: assemblepr.CheckStatus, Name: c.Context,
				State: c.State, CreatedAt: c.CreatedAt,
			})
		}
	}
	return out
}

func buildReviews(pr github.PullRequest) []assemblepr.SubmittedReview {
	out := make([]assemblepr.SubmittedReview, 0, len(pr.Reviews.Nodes))
	for _, r := range pr.Reviews.Nodes {
		oid := ""
		if r.Commit != nil {
			oid = r.Commit.OID
		}
		out = append(out, assemblepr.SubmittedReview{
			ID: r.ID, State: r.State, Body: r.Body,
			CommitOID: oid, URL: r.URL, ViewerDidAuthor: r.ViewerDidAuthor,
		})
	}
	return out
}

func buildLinkedIssue(
	title string, issues []linear.Issue,
) assemblepr.LinkedIssueFact {
	if assemblepr.ExtractIssueID(title).Kind != assemblepr.IssueFound {
		return assemblepr.LinkedIssueFact{}
	}
	switch len(issues) {
	case 0:
		return assemblepr.LinkedIssueFact{Presence: assemble.Absent}
	case 1:
		return assemblepr.LinkedIssueFact{
			Presence: assemble.Known, Description: issues[0].Description,
			TruncatedLists: issueTruncatedLists(issues[0]),
		}
	default:
		return assemblepr.LinkedIssueFact{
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
