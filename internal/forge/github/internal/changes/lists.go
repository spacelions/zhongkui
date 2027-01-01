package changes

import (
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/forge/github/internal/pullrequest"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
)

// The changes of a pull request's lists: its checks, reviews and comments.

// result is one check that has its result.
type result struct {
	id, name, result, who, link string
	at                          time.Time
}

// results returns the checks of commit that have their result: a run that has
// completed, and a commit status that is not pending.
func results(commit *response.GitHubCommit) []result {
	if commit == nil || commit.StatusCheckRollup == nil {
		return nil
	}
	var all []result
	for _, c := range commit.StatusCheckRollup.Contexts.Nodes {
		switch {
		case c.Status == "COMPLETED":
			all = append(all, result{
				c.ID, c.Name, c.Conclusion, c.CheckSuite.App.Slug,
				c.Permalink, c.CompletedAt,
			})
		case c.State != "" && c.State != "PENDING":
			all = append(all, result{
				c.ID, c.Context, c.State, c.Creator.Login, c.TargetURL,
				c.CreatedAt,
			})
		}
	}
	return all
}

// checks notes each result of a check on the latest commit and on the merge
// commit that was not kept. On a kept pull request it counts from when its
// repository was first polled: a run that ran again with the same result is
// seen only when something else changes.
func (d *diff) checks(before response.GitHubPullRequest) {
	type known struct{ id, result string }
	stored := map[known]bool{}
	for _, commit := range []*response.GitHubCommit{
		pullrequest.Latest(before), before.MergeCommit,
	} {
		for _, r := range results(commit) {
			stored[known{r.id, r.result}] = true
		}
	}
	for _, on := range []struct {
		kind   string
		commit *response.GitHubCommit
	}{
		{"check", pullrequest.Latest(d.now)},
		{"check after merge", d.now.MergeCommit},
	} {
		for _, r := range results(on.commit) {
			counted := counts(r.at, d.watch.From)
			if d.before != nil {
				counted = !stored[known{r.id, r.result}] &&
					(r.at.IsZero() || !r.at.Before(d.watch.Followed))
			}
			if counted {
				d.add(on.kind, r.name+": "+r.result, Change{
					Who: r.who, Happened: r.at, Link: r.link,
				})
			}
		}
	}
}

// reviews notes each new review and each new comment on code. A review that
// only comments and says nothing gives nothing of its own: GitHub wraps each
// reply on a line of code in one.
func (d *diff) reviews(before response.GitHubPullRequest) {
	stored := map[string]bool{}
	for _, r := range before.Reviews.Nodes {
		stored[r.ID] = true
		for _, c := range r.Comments.Nodes {
			stored[c.ID] = true
		}
	}
	for _, r := range d.now.Reviews.Nodes {
		if !counts(r.SubmittedAt, d.watch.From) {
			continue
		}
		says := strings.TrimSpace(r.Body) != ""
		if !stored[r.ID] && (r.State != "COMMENTED" || says) {
			d.add("review", r.State, Change{
				Text: r.Body, Who: r.Author.Login, Happened: r.SubmittedAt,
				Link: r.URL,
			})
		}
		// A comment on code may have been a draft for hours: its review says
		// when it could be read.
		for _, c := range r.Comments.Nodes {
			if !stored[c.ID] {
				d.add("code comment", "", Change{
					Text: c.Body, Who: c.Author.Login,
					Happened: r.SubmittedAt, Link: c.URL,
				})
			}
		}
	}
}

// comments notes each new comment.
func (d *diff) comments(before response.GitHubPullRequest) {
	stored := map[string]bool{}
	for _, c := range before.Comments.Nodes {
		stored[c.ID] = true
	}
	for _, c := range d.now.Comments.Nodes {
		if !stored[c.ID] && counts(c.CreatedAt, d.watch.From) {
			d.add("comment", "", Change{
				Text: c.Body, Who: c.Author.Login, Happened: c.CreatedAt,
				Link: c.URL,
			})
		}
	}
}
