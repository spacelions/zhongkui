package forge

import (
	"context"
	"fmt"
	"strings"

	"github.com/spacelions/zhongkui/internal/forge/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/forge/internal/pullrequest"
	"github.com/spacelions/zhongkui/internal/forge/internal/response"
	"github.com/spacelions/zhongkui/internal/forge/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
)

// PullRequestsQuery reads the pull requests and main branches that this door
// kept, in zk's words; the review runner and the dashboard get one.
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
	kept, mains, err := storage.Open(ctx, q.store, repositories)
	lower := lowered(mains)
	pullRequests := make([]PullRequest, 0, len(kept))
	for _, p := range kept {
		pullRequests = append(pullRequests, withChecks(p, lower))
	}
	return pullRequests, err
}

// One returns the kept pull request of repository and number, open or not,
// with how each check that its main branch requires stands, and whether it
// is kept.
func (q PullRequestsQuery) One(
	ctx context.Context, repository string, number int,
) (PullRequest, bool, error) {
	kept, found, mains, err := storage.One(ctx, q.store, repository, number)
	if err != nil || !found {
		return PullRequest{}, false, err
	}
	return withChecks(kept, lowered(mains)), true, nil
}

// MainBranches returns what was kept of each repository's main branch.
func (q PullRequestsQuery) MainBranches(
	ctx context.Context,
) (MainBranches, error) {
	kept, err := storage.MainBranches(ctx, q.store)
	branches := make(MainBranches, len(kept))
	for repository, branch := range lowered(kept) {
		branches[repository] = translatedMainBranch(branch)
	}
	return branches, err
}

// lowered returns kept by lower-case owner/name.
func lowered(
	kept map[string]mainbranch.Summary,
) map[string]mainbranch.Summary {
	lower := make(map[string]mainbranch.Summary, len(kept))
	for repository, branch := range kept {
		lower[strings.ToLower(repository)] = branch
	}
	return lower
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
		Title: p.Title, URL: p.URL, Body: p.Body, State: states[p.State],
		Draft: p.IsDraft, Author: p.Author.Login, Head: p.HeadRefOID,
		Additions: p.Additions, Deletions: p.Deletions,
		ChangedFiles: p.ChangedFiles, CreatedAt: p.CreatedAt,
		UpdatedAt: p.UpdatedAt,
	}
	for _, list := range pullrequest.TruncatedLists(p) {
		out.CutShort = append(out.CutShort, List(list))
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

// states are the service's states of a pull request in zk's words.
var states = map[string]PullRequestState{
	"OPEN": PullRequestOpen, "MERGED": PullRequestMerged,
	"CLOSED": PullRequestClosed, pullrequest.Gone: PullRequestGone,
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
		ID: r.ID, Author: r.Author.Login, StateText: r.State, Body: r.Body,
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

// translatedCheck returns c in zk's words, with what the service says of it
// as text: a check run when it has a name, and a commit status otherwise.
func translatedCheck(c response.GitHubCheck) Check {
	if c.Name == "" {
		return Check{
			Name: c.Context, Text: "StatusContext: state=" + c.State,
			CreatedAt: c.CreatedAt, URL: c.TargetURL,
		}
	}
	return Check{
		Name: c.Name, Text: fmt.Sprintf(
			"CheckRun (app=%s id=%d): status=%s conclusion=%s",
			c.CheckSuite.App.Slug, c.CheckSuite.App.DatabaseID, c.Status,
			c.Conclusion,
		),
		CompletedAt: c.CompletedAt, CreatedAt: c.CreatedAt, URL: c.Permalink,
	}
}
