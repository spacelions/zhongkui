package github

import (
	"context"
	"errors"
	"strings"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/github/internal/pullrequest"
	"github.com/spacelions/zhongkui/internal/github/internal/response"
	"github.com/spacelions/zhongkui/internal/github/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
)

// PullRequestsQuery reads the kept pull requests and main metadata, in zk's
// words, inside a read of the store; the review runner and the dashboard
// get one.
type PullRequestsQuery struct{}

// NewPullRequestsQuery returns a PullRequestsQuery.
func NewPullRequestsQuery() PullRequestsQuery {
	return PullRequestsQuery{}
}

// Open returns, inside db, the kept open pull requests of repositories,
// with how each check that their main branch requires stands.
func (q PullRequestsQuery) Open(
	ctx context.Context, db bun.IDB, repositories []string,
) ([]PullRequest, error) {
	return q.OpenWithMainBranches(MainBranches{})(ctx, db, repositories)
}

// OpenWithMainBranches returns the read of the kept open pull requests of
// the repositories that the store hands it, with how each check that their
// main branch requires stands, which also puts what was kept of each
// repository's main branch into branches, in the same read.
func (PullRequestsQuery) OpenWithMainBranches(
	branches MainBranches,
) store.OpenPullRequests[PullRequest] {
	return func(
		ctx context.Context, db bun.IDB, repositories []string,
	) ([]PullRequest, error) {
		kept, err := storage.Open(ctx, db, repositories)
		mains, mainsErr := branches.read(ctx, db)
		pullRequests := make([]PullRequest, 0, len(kept))
		for _, p := range kept {
			pullRequests = append(pullRequests, withChecks(p, mains))
		}
		return pullRequests, errors.Join(err, mainsErr)
	}
}

// OneWithMainBranch returns the read of the kept pull request of a
// repository and number, open or not, with how each check that its main
// branch requires stands, which also puts what was kept of its repository's
// main branch into branches, in the same read.
func (PullRequestsQuery) OneWithMainBranch(
	branches MainBranches,
) store.OnePullRequest[PullRequest] {
	return func(
		ctx context.Context, db bun.IDB, repository string, number int,
	) (PullRequest, bool, error) {
		kept, ok, err := storage.One(ctx, db, repository, number)
		if !ok || err != nil {
			return PullRequest{}, ok, err
		}
		mains, err := branches.read(ctx, db)
		return withChecks(kept, mains), true, err
	}
}

// read puts, inside db, what was kept of each repository's main branch into
// m, and returns it as kept, by lower-case owner/name as m.
func (m MainBranches) read(
	ctx context.Context, db bun.IDB,
) (map[string]mainbranch.Summary, error) {
	kept, err := storage.MainBranches(ctx, db)
	lower := make(map[string]mainbranch.Summary, len(kept))
	for repository, branch := range kept {
		lower[strings.ToLower(repository)] = branch
		m[strings.ToLower(repository)] = translatedMainBranch(branch)
	}
	return lower, err
}

// withChecks returns p in zk's words, with how each check that its main
// branch, among mains, requires stands.
func withChecks(
	p response.GitHubPullRequest, mains map[string]mainbranch.Summary,
) PullRequest {
	out := translated(p)
	branch := mains[strings.ToLower(p.Repository.NameWithOwner)]
	for _, r := range pullrequest.Required(p, branch.RequiredChecks) {
		out.RequiredChecks = append(out.RequiredChecks, RequiredCheckOutcome{
			Name: r.Name, Outcome: CheckOutcome(r.Outcome), Text: r.Text,
			AllPassed: r.AllPassed, AllPassedOrFailed: r.AllPassedOrFailed,
		})
	}
	return out
}

// translatedMainBranch returns kept in zk's words.
func translatedMainBranch(kept mainbranch.Summary) MainBranch {
	return MainBranch{
		SHA: kept.SHA, Settings: Settings(kept.SettingsStatus),
		SettingsText: kept.SettingsText, Rules: Rules(kept.RulesStatus),
	}
}

// translated returns p in zk's words.
func translated(p response.GitHubPullRequest) PullRequest {
	out := PullRequest{
		Repository: p.Repository.NameWithOwner, Number: p.Number,
		Title: p.Title, URL: p.URL, Body: p.Body, State: translatedState(p.State),
		Draft: p.IsDraft, Author: p.Author.Login, Head: p.HeadRefOID,
		Additions: p.Additions, Deletions: p.Deletions,
		ChangedFiles: p.ChangedFiles, CreatedAt: p.CreatedAt,
		UpdatedAt: p.UpdatedAt, CutShort: pullrequest.TruncatedLists(p),
	}
	switch {
	case p.IsCrossRepository == nil:
		out.Origin = OriginUnknown
	case *p.IsCrossRepository:
		out.Origin = OriginFork
	default:
		out.Origin = OriginSame
	}
	for _, c := range p.Comments.Nodes {
		out.Comments = append(out.Comments, translatedComment(c))
	}
	for _, r := range p.Reviews.Nodes {
		out.Reviews = append(out.Reviews, translatedReview(r))
	}
	for _, c := range p.Commits.Nodes {
		out.Commits = append(out.Commits, translatedCommit(c.Commit))
	}
	return out
}

// translatedState returns state in zk's words, "" for one zk does not know.
func translatedState(state string) PullRequestState {
	switch s := PullRequestState(state); s {
	case PullRequestOpen, PullRequestMerged, PullRequestClosed,
		PullRequestGone:
		return s
	default:
		return ""
	}
}

// translatedComment returns c in zk's words.
func translatedComment(c response.GitHubComment) Comment {
	return Comment{
		Author: c.Author.Login, Body: c.Body, Path: c.Path,
		Line: c.Line, URL: c.URL, CreatedAt: c.CreatedAt,
	}
}

// translatedReview returns r in zk's words.
func translatedReview(r response.GitHubReview) Review {
	out := Review{
		ID: r.ID, Author: r.Author.Login, State: r.State, Body: r.Body,
		URL: r.URL, SubmittedAt: r.SubmittedAt, Ours: pullrequest.Ours(r),
	}
	if r.Commit != nil {
		out.Commit = r.Commit.OID
	}
	for _, c := range r.Comments.Nodes {
		out.Comments = append(out.Comments, translatedComment(c))
	}
	return out
}

// translatedCommit returns c, with its checks, in zk's words.
func translatedCommit(c response.GitHubCommit) Commit {
	out := Commit{
		SHA: c.OID, URL: c.URL, Headline: c.MessageHeadline,
		CommittedAt: c.CommittedDate, AuthorLogin: c.Author.User.Login,
		AuthorName: c.Author.Name,
	}
	if c.StatusCheckRollup == nil {
		return out
	}
	for _, check := range c.StatusCheckRollup.Contexts.Nodes {
		out.Checks = append(out.Checks, translatedCheck(check))
	}
	return out
}

// translatedCheck returns c in zk's words: a check run when it has a name,
// and a commit status otherwise.
func translatedCheck(c response.GitHubCheck) Check {
	if c.Name == "" {
		return Check{
			Kind: CheckStatus, Name: c.Context, State: c.State,
			CreatedAt: c.CreatedAt, URL: c.TargetURL,
		}
	}
	return Check{
		Kind: CheckRun, Name: c.Name, App: c.CheckSuite.App.Slug,
		AppID: c.CheckSuite.App.DatabaseID, Status: c.Status,
		Conclusion: c.Conclusion, CompletedAt: c.CompletedAt,
		CreatedAt: c.CreatedAt, URL: c.Permalink,
	}
}
