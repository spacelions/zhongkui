package github

import (
	"context"
	"errors"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/github/internal/client"
	"github.com/spacelions/zhongkui/internal/github/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
)

// errZeroQuery is the error of a PullRequestsQuery not made by its New.
var errZeroQuery = errors.New(
	"github: a PullRequestsQuery that NewPullRequestsQuery did not make",
)

// PullRequestsQuery reads the kept pull requests and main metadata, in zk's
// words, inside a read of the store; the review runner and the dashboard
// get one.
type PullRequestsQuery struct {
	made bool
}

// NewPullRequestsQuery returns a PullRequestsQuery.
func NewPullRequestsQuery() PullRequestsQuery {
	return PullRequestsQuery{made: true}
}

// Open returns, inside db, the kept open pull requests of repositories.
func (q PullRequestsQuery) Open(
	ctx context.Context, db bun.IDB, repositories []string,
) ([]PullRequest, error) {
	if !q.made {
		return nil, errZeroQuery
	}
	kept, err := storage.Open(ctx, db, repositories)
	pullRequests := make([]PullRequest, 0, len(kept))
	for _, p := range kept {
		pullRequests = append(pullRequests, translated(p))
	}
	return pullRequests, err
}

// One returns, inside db, the kept pull request of repository and number,
// open or not, and whether one is kept.
func (q PullRequestsQuery) One(
	ctx context.Context, db bun.IDB, repository string, number int,
) (PullRequest, bool, error) {
	if !q.made {
		return PullRequest{}, false, errZeroQuery
	}
	kept, ok, err := storage.One(ctx, db, repository, number)
	if !ok || err != nil {
		return PullRequest{}, ok, err
	}
	return translated(kept), true, nil
}

// Main returns what the record of the last look at GitHub keeps of
// repository's main branch, and whether it keeps anything.
func (q PullRequestsQuery) Main(
	look store.Look, repository string,
) (Main, bool, error) {
	if !q.made {
		return Main{}, false, errZeroQuery
	}
	kept, ok, err := storage.Main(look, repository)
	if !ok || err != nil {
		return Main{}, ok, err
	}
	main := Main{
		SHA: kept.SHA, Settings: Settings(kept.SettingsStatus),
		SettingsText: kept.SettingsText, Rules: Rules(kept.RulesStatus),
	}
	for _, rc := range kept.RequiredChecks {
		main.RequiredChecks = append(main.RequiredChecks,
			RequiredCheck{Name: rc.Name, AppID: rc.AppID})
	}
	return main, true, nil
}

// translated returns p in zk's words.
func translated(p client.PullRequest) PullRequest {
	out := PullRequest{
		Repository: p.Repository.NameWithOwner, Number: p.Number,
		Title: p.Title, URL: p.URL, Body: p.Body, State: p.State,
		Draft: p.IsDraft, Author: p.Author.Login, Head: p.HeadRefOID,
		Additions: p.Additions, Deletions: p.Deletions,
		ChangedFiles: p.ChangedFiles, CreatedAt: p.CreatedAt,
		UpdatedAt: p.UpdatedAt, CutShort: p.TruncatedLists(),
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

// translatedComment returns c in zk's words.
func translatedComment(c client.Comment) Comment {
	return Comment{
		Author: c.Author.Login, Body: c.Body, Path: c.Path,
		Line: c.Line, URL: c.URL, CreatedAt: c.CreatedAt,
	}
}

// translatedReview returns r in zk's words.
func translatedReview(r client.Review) Review {
	out := Review{
		ID: r.ID, Author: r.Author.Login, State: r.State, Body: r.Body,
		URL: r.URL, SubmittedAt: r.SubmittedAt, Ours: r.ViewerDidAuthor,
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
func translatedCommit(c client.Commit) Commit {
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
func translatedCheck(c client.Check) Check {
	if c.Name == "" {
		return Check{
			Kind: CheckStatus, Name: c.Context, State: c.State,
			CreatedAt: c.CreatedAt, URL: c.TargetURL,
		}
	}
	return Check{
		Kind: CheckRun, Name: c.Name, App: c.CheckSuite.App.Slug,
		AppID: c.CheckSuite.App.DatabaseID, Status: c.Status,
		Conclusion: c.Conclusion, StartedAt: c.StartedAt,
		CompletedAt: c.CompletedAt, CreatedAt: c.CreatedAt,
		URL: c.Permalink, DatabaseID: c.DatabaseID,
	}
}
