package github

import (
	"context"
	"fmt"
	"strings"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/pullrequest"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
)

// PullRequests reads the pull requests and main branches kept in GitHub's
// temporary raw storage, translating them into internal/forge values. Replaced
// by internal/forge/sqlite in PR 2d.
type PullRequests struct {
	store store.Store
}

// NewPullRequests returns a PullRequests reader backed by s.
func NewPullRequests(s store.Store) PullRequests {
	return PullRequests{store: s}
}

// Open returns the kept open pull requests of repositories, with how each
// check that their main branch requires stands.
func (q PullRequests) Open(
	ctx context.Context, repositories []string,
) ([]forge.PullRequest, error) {
	if len(repositories) == 0 {
		return nil, nil
	}
	kept, mains, err := storage.Open(ctx, q.store, repositories)
	if err != nil {
		return nil, err
	}
	lower := lowered(mains)
	pullRequests := make([]forge.PullRequest, 0, len(kept))
	for _, p := range kept {
		built, buildErr := withChecks(p, lower)
		if buildErr != nil {
			return nil, buildErr
		}
		pullRequests = append(pullRequests, built)
	}
	return pullRequests, nil
}

// One returns the kept pull request of repository and number, open or not,
// with how each check that its main branch requires stands.
func (q PullRequests) One(
	ctx context.Context, repository string, number int,
) (forge.PullRequest, bool, error) {
	kept, found, mains, err := storage.One(ctx, q.store, repository, number)
	if err != nil || !found {
		return forge.PullRequest{}, false, err
	}
	built, err := withChecks(kept, lowered(mains))
	if err != nil {
		return forge.PullRequest{}, false, err
	}
	return built, true, nil
}

// MainBranches returns what was kept of each repository's main branch.
func (q PullRequests) MainBranches(
	ctx context.Context,
) (forge.MainBranches, error) {
	kept, err := storage.MainBranches(ctx, q.store)
	if err != nil {
		return forge.MainBranches{}, err
	}
	entries := make(map[string]forge.MainBranch, len(kept))
	for repository, branch := range lowered(kept) {
		built, buildErr := translatedMainBranch(branch)
		if buildErr != nil {
			return forge.MainBranches{}, buildErr
		}
		entries[repository] = built
	}
	return forge.NewMainBranches(entries)
}

func lowered(
	kept map[string]mainbranch.Summary,
) map[string]mainbranch.Summary {
	lower := make(map[string]mainbranch.Summary, len(kept))
	for repository, branch := range kept {
		lower[strings.ToLower(repository)] = branch
	}
	return lower
}

func withChecks(
	p response.GitHubPullRequest, mains map[string]mainbranch.Summary,
) (forge.PullRequest, error) {
	out, err := translated(p)
	if err != nil {
		return forge.PullRequest{}, err
	}
	branch := mains[strings.ToLower(p.Repository.NameWithOwner)]
	var checks []forge.RequiredCheckOutcome
	for _, r := range pullrequest.Required(p, branch.RequiredChecks) {
		outcome, buildErr := forge.NewRequiredCheckOutcome(
			r.Name, forge.CheckOutcome(r.Outcome), r.Text,
			r.AllPassed, r.AllPassedOrFailed,
		)
		if buildErr != nil {
			return forge.PullRequest{}, buildErr
		}
		checks = append(checks, outcome)
	}
	return out.WithRequiredChecks(checks), nil
}

func translatedMainBranch(kept mainbranch.Summary) (forge.MainBranch, error) {
	return forge.NewMainBranch(forge.MainBranchInput{
		SHA: kept.SHA, Settings: forge.Settings(kept.SettingsStatus),
		SettingsText: kept.SettingsText, Rules: forge.Rules(kept.RulesStatus),
	})
}

func translated(p response.GitHubPullRequest) (forge.PullRequest, error) {
	in := forge.PullRequestInput{
		Repository: p.Repository.NameWithOwner, Number: p.Number,
		Title: p.Title, URL: p.URL, Body: p.Body, State: states[p.State],
		Draft: p.IsDraft, Author: p.Author.Login, Head: p.HeadRefOID,
		Additions: p.Additions, Deletions: p.Deletions,
		ChangedFiles: p.ChangedFiles, CreatedAt: p.CreatedAt,
		UpdatedAt: p.UpdatedAt,
	}
	for _, list := range pullrequest.TruncatedLists(p) {
		in.CutShort = append(in.CutShort, forge.List(list))
	}
	switch {
	case p.IsCrossRepository == nil:
		in.Origin = forge.OriginUnknown
	case *p.IsCrossRepository:
		in.Origin = forge.OriginFork
	default:
		in.Origin = forge.OriginSame
	}
	for _, c := range p.Comments.Nodes {
		comment, err := translatedComment(c)
		if err != nil {
			return forge.PullRequest{}, err
		}
		in.Comments = append(in.Comments, comment)
	}
	for _, r := range p.Reviews.Nodes {
		review, err := translatedReview(r)
		if err != nil {
			return forge.PullRequest{}, err
		}
		in.Reviews = append(in.Reviews, review)
	}
	for _, c := range p.Commits.Nodes {
		commit, err := translatedCommit(c.Commit)
		if err != nil {
			return forge.PullRequest{}, err
		}
		in.Commits = append(in.Commits, commit)
	}
	return forge.NewPullRequest(in)
}

var states = map[string]forge.PullRequestState{
	"OPEN": forge.PullRequestOpen, "MERGED": forge.PullRequestMerged,
	"CLOSED": forge.PullRequestClosed, pullrequest.Gone: forge.PullRequestGone,
}

func translatedComment(c response.GitHubComment) (forge.Comment, error) {
	return forge.NewComment(forge.CommentInput{
		Author: c.Author.Login, Body: c.Body, Path: c.Path,
		Line: c.Line, URL: c.URL, CreatedAt: c.CreatedAt,
	})
}

func translatedReview(r response.GitHubReview) (forge.Review, error) {
	in := forge.ReviewInput{
		ID: r.ID, Author: r.Author.Login, StateText: r.State, Body: r.Body,
		URL: r.URL, SubmittedAt: r.SubmittedAt, Ours: pullrequest.Ours(r),
	}
	if r.Commit != nil {
		in.Commit = r.Commit.OID
	}
	for _, c := range r.Comments.Nodes {
		comment, err := translatedComment(c)
		if err != nil {
			return forge.Review{}, err
		}
		in.Comments = append(in.Comments, comment)
	}
	return forge.NewReview(in)
}

func translatedCommit(c response.GitHubCommit) (forge.Commit, error) {
	in := forge.CommitInput{
		SHA: c.OID, URL: c.URL, Headline: c.MessageHeadline,
		CommittedAt: c.CommittedDate, AuthorLogin: c.Author.User.Login,
		AuthorName: c.Author.Name,
	}
	if c.StatusCheckRollup == nil {
		return forge.NewCommit(in)
	}
	for _, check := range c.StatusCheckRollup.Contexts.Nodes {
		built, err := translatedCheck(check)
		if err != nil {
			return forge.Commit{}, err
		}
		in.Checks = append(in.Checks, built)
	}
	return forge.NewCommit(in)
}

func translatedCheck(c response.GitHubCheck) (forge.Check, error) {
	if c.Name == "" {
		return forge.NewCheck(forge.CheckInput{
			Name: c.Context, Text: "StatusContext: state=" + c.State,
			CreatedAt: c.CreatedAt, URL: c.TargetURL,
		})
	}
	return forge.NewCheck(forge.CheckInput{
		Name: c.Name, Text: fmt.Sprintf(
			"CheckRun (app=%s id=%d): status=%s conclusion=%s",
			c.CheckSuite.App.Slug, c.CheckSuite.App.DatabaseID, c.Status,
			c.Conclusion,
		),
		CompletedAt: c.CompletedAt, CreatedAt: c.CreatedAt, URL: c.Permalink,
	})
}
