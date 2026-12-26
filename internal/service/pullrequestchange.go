package service

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/store"
)

// finished are the states in which a pull request is over, with the kind of
// change that each gives.
var finished = map[string]string{"MERGED": "merged", "CLOSED": "closed"}

// pullRequestDiff compares one pull request as GitHub answers it with how it
// was stored.
type pullRequestDiff struct {
	now github.PullRequest
	// before is nil for one that is not stored.
	before *github.PullRequest
	// followed is since when its repository's changes are written down, and
	// from the time from which one counts.
	followed, from, noticed time.Time
	changes                 []store.Change
}

// pullRequestChanges returns what changed in pulls since they were stored as
// stored. A row without the time of its opening was written by a zk that did
// not keep what this compares, and counts as none. A pull request that GitHub
// no longer returns gives no change: its state is zk's own.
func pullRequestChanges(
	w watched, pulls, stored []github.PullRequest,
) []store.Change {
	before := map[string]*github.PullRequest{}
	for _, p := range stored {
		if !p.CreatedAt.IsZero() {
			before[p.Key()] = &p
		}
	}
	var changes []store.Change
	for _, p := range pulls {
		repository := strings.ToLower(p.Repository.NameWithOwner)
		from, ok := w.from(repository)
		if !ok || p.State == goneState {
			continue
		}
		d := pullRequestDiff{
			now: p, before: before[p.Key()], followed: w.since[repository],
			from: from, noticed: w.asked,
		}
		changes = append(changes, d.compare()...)
	}
	return changes
}

// compare returns the changes of the pull request.
func (d *pullRequestDiff) compare() []store.Change {
	before := github.PullRequest{}
	if d.before != nil {
		before = *d.before
	}
	d.commits(before)
	d.checks(before)
	d.reviews(before)
	d.comments(before)
	d.conflict(before)
	d.end(before)
	return d.changes
}

// add notes a change of this kind, to is, made as by says. Without a link of
// its own it takes the pull request's.
func (d *pullRequestDiff) add(kind, is string, by store.Change) {
	by.Service, by.Item = store.GitHub, d.now.Key()
	by.Kind, by.New, by.Noticed = kind, is, d.noticed
	by.Link = cmp.Or(by.Link, d.now.URL)
	d.changes = append(d.changes, by)
}

// commits notes a new pull request, or else a new latest commit.
func (d *pullRequestDiff) commits(before github.PullRequest) {
	now := d.now
	if d.before == nil && counts(now.CreatedAt, d.from) {
		d.add("opened", now.Title, store.Change{
			Who: now.Author.Login, Happened: now.CreatedAt,
		})
		return
	}
	var head github.Commit
	if len(now.Commits.Nodes) > 0 {
		head = now.Commits.Nodes[0].Commit
	}
	changed := before.HeadRefOID != now.HeadRefOID
	if d.before == nil {
		changed = counts(head.CommittedDate, d.from)
	}
	if !changed {
		return
	}
	d.add("commit", head.MessageHeadline, store.Change{
		Who:      cmp.Or(head.Author.User.Login, head.Author.Name),
		Happened: head.CommittedDate, Link: head.URL,
	})
}

// result is one check that has its result.
type result struct {
	id, name, result, who, link string
	at                          time.Time
}

// results returns the checks of commit that have their result: a run that has
// completed, and a commit status that is not pending.
func results(commit *github.Commit) []result {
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

// latest returns the latest commit of p, or nil.
func latest(p github.PullRequest) *github.Commit {
	if len(p.Commits.Nodes) == 0 {
		return nil
	}
	return &p.Commits.Nodes[0].Commit
}

// checks notes each result of a check on the latest commit and on the merge
// commit that was not stored. On a stored pull request it counts from when its
// repository was first looked at: a run that ran again with the same result is
// seen only when something else changes.
func (d *pullRequestDiff) checks(before github.PullRequest) {
	type known struct{ id, result string }
	stored := map[known]bool{}
	for _, commit := range []*github.Commit{latest(before), before.MergeCommit} {
		for _, r := range results(commit) {
			stored[known{r.id, r.result}] = true
		}
	}
	for _, on := range []struct {
		kind   string
		commit *github.Commit
	}{
		{"check", latest(d.now)},
		{"check after merge", d.now.MergeCommit},
	} {
		for _, r := range results(on.commit) {
			counted := counts(r.at, d.from)
			if d.before != nil {
				counted = !stored[known{r.id, r.result}] &&
					(r.at.IsZero() || !r.at.Before(d.followed))
			}
			if counted {
				d.add(on.kind, r.name+": "+r.result, store.Change{
					Who: r.who, Happened: r.at, Link: r.link,
				})
			}
		}
	}
}

// reviews notes each new review and each new comment on code. A review that
// only comments and says nothing gives nothing of its own: GitHub wraps each
// reply on a line of code in one.
func (d *pullRequestDiff) reviews(before github.PullRequest) {
	stored := map[string]bool{}
	for _, r := range before.Reviews.Nodes {
		stored[r.ID] = true
		for _, c := range r.Comments.Nodes {
			stored[c.ID] = true
		}
	}
	for _, r := range d.now.Reviews.Nodes {
		if !counts(r.SubmittedAt, d.from) {
			continue
		}
		text := firstLines(r.Body)
		if !stored[r.ID] && (r.State != "COMMENTED" || text != "") {
			value := r.State
			if text != "" {
				value += ": " + text
			}
			d.add("review", value, store.Change{
				Who: r.Author.Login, Happened: r.SubmittedAt, Link: r.URL,
			})
		}
		// A comment on code may have been a draft for hours: its review says
		// when it could be read.
		for _, c := range r.Comments.Nodes {
			if !stored[c.ID] {
				d.add("code comment", firstLines(c.Body), store.Change{
					Who: c.Author.Login, Happened: r.SubmittedAt, Link: c.URL,
				})
			}
		}
	}
}

// comments notes each new comment.
func (d *pullRequestDiff) comments(before github.PullRequest) {
	stored := map[string]bool{}
	for _, c := range before.Comments.Nodes {
		stored[c.ID] = true
	}
	for _, c := range d.now.Comments.Nodes {
		if !stored[c.ID] && counts(c.CreatedAt, d.from) {
			d.add("comment", firstLines(c.Body), store.Change{
				Who: c.Author.Login, Happened: c.CreatedAt, Link: c.URL,
			})
		}
	}
}

// conflict notes that an open pull request can no longer be merged: GitHub
// names nobody and no time for it.
func (d *pullRequestDiff) conflict(before github.PullRequest) {
	if d.now.State != "OPEN" || d.now.Mergeable != "CONFLICTING" {
		return
	}
	known := []string{"MERGEABLE", "CONFLICTING"}
	if before.Mergeable == "MERGEABLE" ||
		!slices.Contains(known, before.Mergeable) &&
			d.now.CreatedAt.After(d.followed) {
		d.add("conflict", "", store.Change{})
	}
}

// end notes that the pull request was merged or closed. One that is not stored
// counts by the time of its closing; open again since, it was not.
func (d *pullRequestDiff) end(before github.PullRequest) {
	kind, over := finished[d.now.State]
	if !over {
		return
	}
	var closed github.ClosedEvent
	if events := d.now.TimelineItems.Nodes; len(events) > 0 {
		closed = events[0]
	}
	changed := before.State != d.now.State
	if d.before == nil {
		changed = counts(closed.CreatedAt, d.from)
	}
	if changed {
		d.add(kind, "", store.Change{
			Who: closed.Actor.Login, Happened: closed.CreatedAt,
			Link: closed.URL,
		})
	}
}
