// Package translate converts GitHub API response shapes into immutable
// internal/forge domain values immediately at the GitHub adapter boundary.
package translate

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
)

// SubmittedStates are the states of a review that has been submitted; zk asks
// GitHub for reviews in these states only.
var SubmittedStates = []string{
	"APPROVED", "CHANGES_REQUESTED", "COMMENTED", "DISMISSED",
}

// states maps only GitHub's own pull request states, so a spoofed "GONE" from
// the remote service becomes "" instead of forge.PullRequestGone.
var states = map[string]forge.PullRequestState{
	"OPEN":   forge.PullRequestOpen,
	"MERGED": forge.PullRequestMerged,
	"CLOSED": forge.PullRequestClosed,
}

var mergeability = map[string]forge.Mergeable{
	"MERGEABLE":   forge.MergeableClean,
	"CONFLICTING": forge.MergeableConflicting,
}

// PullRequest converts a GitHub pull request response into a validated
// forge.PullRequest.
func PullRequest(p response.GitHubPullRequest) (forge.PullRequest, error) {
	in := forge.PullRequestInput{
		RemoteID: p.ID, Repository: p.Repository.NameWithOwner,
		Number: p.Number, Title: p.Title, URL: p.URL, Body: p.Body,
		State: states[p.State], Draft: p.IsDraft, Author: p.Author.Login,
		Head: p.HeadRefOID, Additions: p.Additions, Deletions: p.Deletions,
		ChangedFiles: p.ChangedFiles, CreatedAt: p.CreatedAt,
		UpdatedAt: p.UpdatedAt, Origin: originOf(p.IsCrossRepository),
		Mergeable: mergeability[p.Mergeable], CutShort: cutShort(p),
		Closure: closureOf(p),
	}
	var err error
	if in.Comments, err = commentsOf(p.Comments.Nodes); err != nil {
		return forge.PullRequest{}, err
	}
	if in.Reviews, err = reviewsOf(p.Reviews.Nodes); err != nil {
		return forge.PullRequest{}, err
	}
	if in.Commits, err = commitsOf(p.Commits.Nodes); err != nil {
		return forge.PullRequest{}, err
	}
	if in.MergeCommitChecks, err = checksOf(p.MergeCommit); err != nil {
		return forge.PullRequest{}, err
	}
	return forge.NewPullRequest(in)
}

// MainBranch converts GitHub's main-branch summary into a validated
// forge.MainBranch, dropping GitHub-only SettingsBlobID.
func MainBranch(b mainbranch.Summary) (forge.MainBranch, error) {
	var required []forge.RequiredCheck
	for _, rc := range b.RequiredChecks {
		built, err := forge.NewRequiredCheck(rc.Name, rc.AppID)
		if err != nil {
			return forge.MainBranch{}, err
		}
		required = append(required, built)
	}
	return forge.NewMainBranch(forge.MainBranchInput{
		SHA: b.SHA, Settings: forge.Settings(b.SettingsStatus),
		SettingsText: b.SettingsText, Rules: forge.Rules(b.RulesStatus),
		RequiredChecks: required,
	})
}

func originOf(cross *bool) forge.Origin {
	switch {
	case cross == nil:
		return forge.OriginUnknown
	case *cross:
		return forge.OriginFork
	default:
		return forge.OriginSame
	}
}

func closureOf(p response.GitHubPullRequest) *forge.Closure {
	if len(p.TimelineItems.Nodes) == 0 {
		return nil
	}
	ev := p.TimelineItems.Nodes[0]
	cl := forge.NewClosure(ev.Actor.Login, ev.CreatedAt, ev.URL)
	if cl.IsZero() {
		return nil
	}
	return &cl
}

func cutShort(p response.GitHubPullRequest) []forge.List {
	var cut []forge.List
	if len(p.Commits.Nodes) > 0 {
		head := p.Commits.Nodes[0].Commit
		if head.StatusCheckRollup != nil &&
			truncated(head.StatusCheckRollup.Contexts) {
			cut = append(cut, forge.ListChecks)
		}
	}
	if truncated(p.Reviews) {
		cut = append(cut, forge.ListReviews)
	}
	for _, r := range p.Reviews.Nodes {
		if truncated(r.Comments) {
			cut = append(cut, forge.ListReviewComments)
			break
		}
	}
	if truncated(p.Comments) {
		cut = append(cut, forge.ListComments)
	}
	return cut
}

func truncated[T any](l response.GitHubList[T]) bool {
	return l.PageInfo.HasNextPage || l.PageInfo.HasPreviousPage ||
		l.TotalCount > len(l.Nodes)
}

func commentsOf(nodes []response.GitHubComment) ([]forge.Comment, error) {
	if len(nodes) == 0 {
		return nil, nil
	}
	out := make([]forge.Comment, 0, len(nodes))
	for _, c := range nodes {
		built, err := forge.NewComment(forge.CommentInput{
			ID: c.ID, Author: c.Author.Login, Body: c.Body, Path: c.Path,
			Line: c.Line, URL: c.URL, CreatedAt: c.CreatedAt,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, built)
	}
	return out, nil
}

func reviewsOf(nodes []response.GitHubReview) ([]forge.Review, error) {
	if len(nodes) == 0 {
		return nil, nil
	}
	out := make([]forge.Review, 0, len(nodes))
	for _, r := range nodes {
		comments, err := commentsOf(r.Comments.Nodes)
		if err != nil {
			return nil, err
		}
		in := forge.ReviewInput{
			ID: r.ID, Author: r.Author.Login, StateText: r.State,
			Body: r.Body, URL: r.URL, SubmittedAt: r.SubmittedAt,
			Ours:        r.ViewerDidAuthor && slices.Contains(SubmittedStates, strings.ToUpper(r.State)),
			CommentOnly: r.State == "COMMENTED",
			Comments:    comments,
		}
		if r.Commit != nil {
			in.Commit = r.Commit.OID
		}
		built, err := forge.NewReview(in)
		if err != nil {
			return nil, err
		}
		out = append(out, built)
	}
	return out, nil
}

func commitsOf(nodes []response.GitHubHeadCommit) ([]forge.Commit, error) {
	if len(nodes) == 0 {
		return nil, nil
	}
	out := make([]forge.Commit, 0, len(nodes))
	for _, n := range nodes {
		c := n.Commit
		checks, err := checksOf(&c)
		if err != nil {
			return nil, err
		}
		built, err := forge.NewCommit(forge.CommitInput{
			SHA: c.OID, URL: c.URL, Headline: c.MessageHeadline,
			CommittedAt: c.CommittedDate, AuthorLogin: c.Author.User.Login,
			AuthorName: c.Author.Name, Checks: checks,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, built)
	}
	return out, nil
}

func checksOf(c *response.GitHubCommit) ([]forge.Check, error) {
	if c == nil || c.StatusCheckRollup == nil ||
		len(c.StatusCheckRollup.Contexts.Nodes) == 0 {
		return nil, nil
	}
	nodes := c.StatusCheckRollup.Contexts.Nodes
	out := make([]forge.Check, 0, len(nodes))
	for _, chk := range nodes {
		built, err := checkOf(chk)
		if err != nil {
			return nil, err
		}
		out = append(out, built)
	}
	return out, nil
}

func checkOf(c response.GitHubCheck) (forge.Check, error) {
	if c.Name == "" {
		state := strings.ToUpper(c.State)
		attempt := forge.AttemptOther
		switch state {
		case "", "PENDING", "EXPECTED":
			attempt = forge.AttemptPending
		case "SUCCESS":
			attempt = forge.AttemptPassed
		case "FAILURE":
			attempt = forge.AttemptFailed
		}
		reported := ""
		if c.State != "" && c.State != "PENDING" {
			reported = c.State
		}
		return forge.NewCheck(forge.CheckInput{
			ID: c.ID, Name: c.Context, Kind: forge.CheckStatus,
			Attempt: attempt, Reported: reported,
			ResultText: strings.ToLower(c.State),
			Text:       "StatusContext: state=" + c.State,
			Who:        c.Creator.Login, CreatedAt: c.CreatedAt,
			URL: c.TargetURL,
		})
	}
	attempt := forge.AttemptOther
	switch {
	case !strings.EqualFold(c.Status, "COMPLETED"):
		attempt = forge.AttemptPending
	case slices.Contains([]string{"SUCCESS", "SKIPPED", "NEUTRAL"}, strings.ToUpper(c.Conclusion)):
		attempt = forge.AttemptPassed
	case strings.EqualFold(c.Conclusion, "FAILURE"):
		attempt = forge.AttemptFailed
	}
	reported := ""
	if c.Status == "COMPLETED" {
		reported = c.Conclusion
	}
	return forge.NewCheck(forge.CheckInput{
		ID: c.ID, Name: c.Name, Kind: forge.CheckRun,
		Attempt: attempt, Reported: reported,
		ResultText: cmp.Or(strings.ToLower(c.Conclusion), "no conclusion"),
		Text: fmt.Sprintf(
			"CheckRun (app=%s id=%d): status=%s conclusion=%s",
			c.CheckSuite.App.Slug, c.CheckSuite.App.DatabaseID, c.Status,
			c.Conclusion,
		),
		Who: c.CheckSuite.App.Slug, SourceID: c.CheckSuite.App.DatabaseID,
		RunID: c.DatabaseID, StartedAt: c.StartedAt,
		CompletedAt: c.CompletedAt, CreatedAt: c.CreatedAt, URL: c.Permalink,
	})
}
