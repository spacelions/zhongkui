// Package pullrequest is the pull request runner under internal/runner: it
// watches the pull requests that zk stores, turns stored GitHub, Linear and
// git facts into review decisions, and writes them back to zk's database.
// It never starts an AI review or posts to GitHub on its own.
//
// snapshot.go translates stored pull request snapshots into the pure facts
// evaluated by internal/assemble/pullrequest.
package pullrequest

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/assemble"
	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
)

// buildFacts translates a stored pull request snapshot and optional cached
// diff into the pure facts evaluated by internal/assemble/pullrequest.
func buildFacts(
	snap store.PullRequestSnapshot[linear.Issue, github.PullRequest],
	repo string, number int, diff assemblepullrequest.DiffFact,
) (assemblepullrequest.Facts, error) {
	p := snap.PullRequest
	name := cmp.Or(p.Repository.NameWithOwner, repo)
	started := snap.State.Service.Started
	facts := assemblepullrequest.Facts{
		Repository: name, Number: number,
		Followed:   followsRepository(snap.State.Following, name),
		Removed:    !snap.Found || p.State == "GONE",
		GitHubLook: lookHealth(snap.State.GitHub, snap.State.Following, started),
		LinearLook: lookHealth(snap.State.Linear, snap.State.Following, started),
		Diff:       diff,
	}
	if snap.Found {
		facts.State, facts.Title = p.State, p.Title
		facts.HeadSHA, facts.CreatedAt = p.HeadRefOID, p.CreatedAt
		facts.Fork = forkFact(p.IsCrossRepository)
		facts.TruncatedLists = p.TruncatedLists()
		facts.CheckAttempts = buildAttempts(p)
		facts.Reviews = buildReviews(p)
		facts.Issue = buildLinkedIssue(p.Title, snap.Issues)
	}
	raw := snap.State.GitHub.Main[strings.ToLower(name)]
	if err := applyMain(&facts, raw); err != nil {
		return assemblepullrequest.Facts{}, err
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
) assemblepullrequest.LookHealth {
	current := !started.IsZero() && look.Service.Equal(started) &&
		look.Failure == "" && !look.Answered.IsZero() &&
		slices.Equal(look.Following, following)
	return assemblepullrequest.LookHealth{
		Current: current, Failure: look.Failure, Until: look.Until,
	}
}

func forkFact(cross *bool) assemble.Fact[bool] {
	if cross == nil {
		return assemble.Fact[bool]{Presence: assemble.Absent}
	}
	return assemble.Fact[bool]{Presence: assemble.Known, Value: *cross}
}

func applyMain(facts *assemblepullrequest.Facts, raw json.RawMessage) error {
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

func settingsFact(
	main github.RepositoryMain,
) assemblepullrequest.SettingsFact {
	switch main.SettingsStatus {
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

func applyRules(facts *assemblepullrequest.Facts, main github.RepositoryMain) {
	switch main.RulesStatus {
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
	if len(p.Commits.Nodes) == 0 {
		return nil
	}
	commit := p.Commits.Nodes[len(p.Commits.Nodes)-1].Commit
	if commit.StatusCheckRollup == nil ||
		(commit.OID != "" && p.HeadRefOID != "" && commit.OID != p.HeadRefOID) {
		return nil
	}
	nodes := commit.StatusCheckRollup.Contexts.Nodes
	out := make([]assemblepullrequest.Attempt, 0, len(nodes))
	for _, c := range nodes {
		if c.Name != "" {
			out = append(out, assemblepullrequest.Attempt{
				Kind: assemblepullrequest.CheckRun, Name: c.Name,
				AppID: c.CheckSuite.App.DatabaseID, Status: c.Status,
				Conclusion: c.Conclusion, StartedAt: c.StartedAt,
				CompletedAt: c.CompletedAt, CreatedAt: c.CreatedAt,
				DatabaseID: c.DatabaseID,
			})
		} else if c.Context != "" {
			out = append(out, assemblepullrequest.Attempt{
				Kind: assemblepullrequest.CheckStatus, Name: c.Context,
				State: c.State, CreatedAt: c.CreatedAt,
			})
		}
	}
	return out
}

func buildReviews(p github.PullRequest) []assemblepullrequest.SubmittedReview {
	out := make([]assemblepullrequest.SubmittedReview, 0, len(p.Reviews.Nodes))
	for _, r := range p.Reviews.Nodes {
		oid := ""
		if r.Commit != nil {
			oid = r.Commit.OID
		}
		out = append(out, assemblepullrequest.SubmittedReview{
			ID: r.ID, State: r.State, Body: r.Body,
			CommitOID: oid, URL: r.URL, ViewerDidAuthor: r.ViewerDidAuthor,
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
