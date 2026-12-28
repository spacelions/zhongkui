// Package pullrequest is the pull request runner under internal/runner: it
// watches the pull requests that zk stores, turns stored GitHub, Linear and
// git facts into review decisions, prepares and launches automated reviews,
// and settles finished runs back to zk's database.
//
// snapshot.go translates stored pull request snapshots and review runs into
// the pure facts evaluated by internal/assemble/pullrequest.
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
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
)

// buildFacts translates a stored pull request snapshot, prior runs and
// optional cached diff into the pure facts evaluated by
// internal/assemble/pullrequest.
func buildFacts(
	snap store.PullRequestSnapshot[linear.Issue, github.PullRequest],
	repo string, number int, runs []store.Run,
	diff assemblepullrequest.DiffFact,
) (assemblepullrequest.Facts, error) {
	assembleRuns, err := toAssembleRuns(runs)
	if err != nil {
		return assemblepullrequest.Facts{}, err
	}
	p := snap.PullRequest
	name := cmp.Or(p.Repository.NameWithOwner, repo)
	started := snap.State.Service.Started
	facts := assemblepullrequest.Facts{
		Repository: name, Number: number,
		Followed:   followsRepository(snap.State.Following, name),
		Removed:    !snap.Found || p.State == "GONE",
		GitHubLook: lookHealth(snap.State.GitHub, snap.State.Following, started),
		LinearLook: lookHealth(snap.State.Linear, snap.State.Following, started),
		Diff:       diff, Runs: assembleRuns,
	}
	if snap.Found {
		facts.State, facts.Title = p.State, p.Title
		facts.HeadSHA, facts.CreatedAt = p.HeadRefOID, p.CreatedAt
		facts.Fork = forkFact(p.IsCrossRepository)
		facts.TruncatedLists = p.TruncatedLists()
		facts.CheckAttempts, facts.Reviews = buildAttempts(p), buildReviews(p)
		facts.Issue = buildLinkedIssue(p.Title, snap.Issues)
	}
	mainMeta, ok, err := decodeMain(snap.State.GitHub.Main, name)
	if err != nil {
		return assemblepullrequest.Facts{}, err
	}
	if ok && mainMeta.SHA != "" {
		facts.MainSHA, facts.Settings = mainMeta.SHA, settingsFact(mainMeta)
		applyRules(&facts, mainMeta)
	}
	return facts, nil
}

func decodeMain(
	all map[string]json.RawMessage, repo string,
) (github.RepositoryMain, bool, error) {
	raw := all[strings.ToLower(repo)]
	if len(raw) == 0 {
		return github.RepositoryMain{}, false, nil
	}
	var main github.RepositoryMain
	err := json.Unmarshal(raw, &main)
	if err != nil {
		err = fmt.Errorf("decoding stored main metadata for %s: %w", repo, err)
	}
	return main, err == nil, err
}

func toAssembleRuns(runs []store.Run) ([]assemblepullrequest.ReviewRun, error) {
	if len(runs) == 0 {
		return nil, nil
	}
	out := make([]assemblepullrequest.ReviewRun, 0, len(runs))
	for _, r := range runs {
		ar := assemblepullrequest.ReviewRun{
			ID: r.ID, Role: r.Role, Vendor: r.Vendor, Round: r.Round,
			Input:   assemblepullrequest.Input{Head: r.HeadSHA, Detail: r.Criteria},
			State:   assemblepullrequest.ReviewState(r.State),
			Started: r.StartedAt, Ended: r.EndedAt,
			Reason: r.Reason, Verdict: r.Verdict,
			Marker: r.Marker, Link: r.ReviewURL, PostRetryAt: r.NextPostAt,
		}
		if err := applyResultJSON(r, &ar); err != nil {
			return nil, err
		}
		out = append(out, ar)
	}
	return out, nil
}

func applyResultJSON(r store.Run, ar *assemblepullrequest.ReviewRun) error {
	if r.State != store.RunCompleted && r.State != store.RunPosting {
		return nil
	}
	if strings.TrimSpace(r.ResultJSON) == "" {
		return fmt.Errorf("stored %s run %s is missing result_json",
			r.State, r.ID)
	}
	var res form.Result
	if err := json.Unmarshal([]byte(r.ResultJSON), &res); err != nil {
		return fmt.Errorf("decoding stored result_json for %s run %s: %w",
			r.State, r.ID, err)
	}
	if r.Verdict != "" && res.Verdict != r.Verdict {
		return fmt.Errorf(
			"stored %s run %s verdict %q disagrees with result_json %q",
			r.State, r.ID, r.Verdict, res.Verdict,
		)
	}
	ar.FindingCount = len(res.MustChange)
	ar.MustChange, ar.Earlier = res.MustChange, res.Earlier
	if res.SecurityReview != nil {
		ar.SecuritySignal = assemblepullrequest.SecuritySignal(
			res.SecurityReview.Needed,
		)
		ar.SecurityReason = res.SecurityReview.Why
	}
	return nil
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
	cur := !started.IsZero() && look.Service.Equal(started) &&
		look.Failure == "" && !look.Answered.IsZero() &&
		slices.Equal(look.Following, following)
	return assemblepullrequest.LookHealth{
		Current: cur, Failure: look.Failure, Until: look.Until,
	}
}

func forkFact(cross *bool) assemble.Fact[bool] {
	if cross == nil {
		return assemble.Fact[bool]{Presence: assemble.Absent}
	}
	return assemble.Fact[bool]{Presence: assemble.Known, Value: *cross}
}

func settingsFact(main github.RepositoryMain) assemblepullrequest.SettingsFact {
	const prefix = ".zhongkui/config.toml on main is "
	switch main.SettingsStatus {
	case github.SettingsPresent:
		return assemblepullrequest.SettingsFact{
			Presence: assemble.Known, Content: main.SettingsText,
		}
	case github.SettingsMissing:
		return assemblepullrequest.SettingsFact{Presence: assemble.Absent}
	case github.SettingsUnreadable:
		return assemblepullrequest.SettingsFact{
			Presence: assemble.Unavailable, Reason: prefix + "unreadable",
		}
	default:
		return assemblepullrequest.SettingsFact{
			Presence: assemble.Unavailable, Reason: prefix + "unknown",
		}
	}
}

func applyRules(facts *assemblepullrequest.Facts, main github.RepositoryMain) {
	switch main.RulesStatus {
	case github.RulesKnown:
		facts.Rules = assemble.Known
		checks := make([]assemblepullrequest.RequiredCheck,
			len(main.RequiredChecks))
		for i, rc := range main.RequiredChecks {
			checks[i] = assemblepullrequest.RequiredCheck{
				Name: rc.Name, AppID: rc.AppID,
			}
		}
		facts.RequiredChecks = checks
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
		switch {
		case c.Name != "":
			out = append(out, assemblepullrequest.Attempt{
				Kind: assemblepullrequest.CheckRun, Name: c.Name,
				AppID: c.CheckSuite.App.DatabaseID, Status: c.Status,
				Conclusion: c.Conclusion, StartedAt: c.StartedAt,
				CompletedAt: c.CompletedAt, CreatedAt: c.CreatedAt,
				DatabaseID: c.DatabaseID,
			})
		case c.Context != "":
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
	if assemblepullrequest.ExtractIssueID(title).Kind !=
		assemblepullrequest.IssueFound {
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
	for _, c := range [...]struct {
		truncated bool
		name      string
	}{
		{i.StateHistory.PageInfo.HasPreviousPage, "state history"},
		{i.Relations.PageInfo.HasNextPage, "relations"},
		{i.InverseRelations.PageInfo.HasNextPage, "inverse relations"},
		{i.Attachments.PageInfo.HasNextPage, "attachments"},
		{i.Comments.PageInfo.HasNextPage, "comments"},
	} {
		if c.truncated {
			cut = append(cut, c.name)
		}
	}
	return cut
}
