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

// PullRequestsQuery reads the pull requests and main branches that the
// GitHub part kept, in zk's words; the review runner and the dashboard get
// one.
type PullRequestsQuery struct {
	store store.Store
}

// NewPullRequestsQuery returns a PullRequestsQuery that reads what s keeps.
func NewPullRequestsQuery(s store.Store) PullRequestsQuery {
	return PullRequestsQuery{store: s}
}

// Open returns the kept open pull requests of repositories, with how each
// check that their main branch requires stands. With no repository it reads
// nothing.
func (q PullRequestsQuery) Open(
	ctx context.Context, repositories []string,
) ([]PullRequest, error) {
	if len(repositories) == 0 {
		return nil, nil
	}
	var kept []response.GitHubPullRequest
	var mains map[string]mainbranch.Summary
	err := q.store.Read(ctx, func(ctx context.Context, db bun.IDB) error {
		var openErr, mainsErr error
		kept, openErr = storage.Open(ctx, db, repositories)
		mains, mainsErr = keptMainBranches(ctx, db)
		return errors.Join(openErr, mainsErr)
	})
	pullRequests := make([]PullRequest, 0, len(kept))
	for _, p := range kept {
		pullRequests = append(pullRequests, withChecks(p, mains))
	}
	return pullRequests, err
}

// One returns the kept pull request of repository and number, open or not,
// with how each check that its main branch requires stands, and whether it
// is kept.
func (q PullRequestsQuery) One(
	ctx context.Context, repository string, number int,
) (PullRequest, bool, error) {
	var kept response.GitHubPullRequest
	var found bool
	var mains map[string]mainbranch.Summary
	err := q.store.Read(ctx, func(ctx context.Context, db bun.IDB) error {
		var oneErr, mainsErr error
		kept, found, oneErr = storage.One(ctx, db, repository, number)
		mains, mainsErr = keptMainBranches(ctx, db)
		return errors.Join(oneErr, mainsErr)
	})
	if err != nil || !found {
		return PullRequest{}, false, err
	}
	return withChecks(kept, mains), true, nil
}

// MainBranches returns what was kept of each repository's main branch.
func (q PullRequestsQuery) MainBranches(
	ctx context.Context,
) (MainBranches, error) {
	var kept map[string]mainbranch.Summary
	err := q.store.Read(ctx, func(ctx context.Context, db bun.IDB) error {
		var mainsErr error
		kept, mainsErr = keptMainBranches(ctx, db)
		return mainsErr
	})
	branches := make(MainBranches, len(kept))
	for repository, branch := range kept {
		branches[repository] = translatedMainBranch(branch)
	}
	return branches, err
}

// keptMainBranches returns, inside db, what was kept of each repository's
// main branch, by lower-case owner/name.
func keptMainBranches(
	ctx context.Context, db bun.IDB,
) (map[string]mainbranch.Summary, error) {
	kept, err := storage.MainBranches(ctx, db)
	lower := make(map[string]mainbranch.Summary, len(kept))
	for repository, branch := range kept {
		lower[strings.ToLower(repository)] = branch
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
