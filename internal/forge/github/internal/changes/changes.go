// Package changes says what changed in pull requests since the last poll, by
// comparing what GitHub returns now with what was kept.
package changes

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/forge/github/internal/pullrequest"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
)

// Change is one change of a pull request, as a comparison of what GitHub
// returns with the pull request as it was kept finds it.
type Change struct {
	// Item is the pull request's key.
	Item string
	// Kind is what changed, and New to what.
	Kind, New string
	// Text is the whole of a long text that belongs to New, or "".
	Text string
	// Who made the change, or "" when GitHub names nobody.
	Who string
	// Happened is when, or zero when GitHub gives no time.
	Happened time.Time
	Link     string
}

// Watch is since when the changes of a repository count.
type Watch struct {
	// Followed is when zk began to write them down, and From the time from
	// which one counts at this poll: that, or a later one.
	Followed, From time.Time
}

// finished are the states in which a pull request is over, with the kind of
// change that each gives.
var finished = map[string]string{"MERGED": "merged", "CLOSED": "closed"}

// diff compares one pull request as GitHub returns it with how it was kept.
type diff struct {
	now response.GitHubPullRequest
	// before is nil for one that is not kept.
	before  *response.GitHubPullRequest
	watch   Watch
	changes []Change
}

// Of returns what changed in came since kept. watched has, by its name in
// lower case, since when the changes of each repository count; one that it
// does not have is polled for the first time, and gives no change. A row
// without the time of its opening was written by a zk that did not keep what
// this compares, and counts as none. A pull request that GitHub no longer
// returns is its kept self with zk's own state, and gives no change.
func Of(
	kept, came []response.GitHubPullRequest, watched map[string]Watch,
) []Change {
	before := map[string]*response.GitHubPullRequest{}
	for _, p := range kept {
		if !p.CreatedAt.IsZero() {
			before[pullrequest.Key(p)] = &p
		}
	}
	var changes []Change
	for _, p := range came {
		watch, ok := watched[strings.ToLower(p.Repository.NameWithOwner)]
		if !ok {
			continue
		}
		d := diff{now: p, before: before[pullrequest.Key(p)], watch: watch}
		changes = append(changes, d.compare()...)
	}
	return changes
}

// KeepMergeable keeps, in came, what was kept of whether an open pull request
// can be merged while GitHub does not know: it says so as it works it out,
// and the same conflict would be noted again.
func KeepMergeable(kept, came []response.GitHubPullRequest) {
	before := map[string]string{}
	for _, p := range kept {
		before[pullrequest.Key(p)] = p.Mergeable
	}
	for i, p := range came {
		known := before[pullrequest.Key(p)]
		if p.State == "OPEN" && p.Mergeable == "UNKNOWN" && known != "" {
			came[i].Mergeable = known
		}
	}
}

// counts reports whether at is a time that is given and not before from.
func counts(at, from time.Time) bool {
	return !at.IsZero() && !at.Before(from)
}

// compare returns the changes of the pull request.
func (d *diff) compare() []Change {
	before := response.GitHubPullRequest{}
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
func (d *diff) add(kind, is string, by Change) {
	by.Item = pullrequest.Key(d.now)
	by.Kind, by.New = kind, is
	by.Link = cmp.Or(by.Link, d.now.URL)
	d.changes = append(d.changes, by)
}

// commits notes a new pull request, or else a new latest commit.
func (d *diff) commits(before response.GitHubPullRequest) {
	now := d.now
	if d.before == nil && counts(now.CreatedAt, d.watch.From) {
		d.add("opened", now.Title, Change{
			Who: now.Author.Login, Happened: now.CreatedAt,
		})
		return
	}
	var head response.GitHubCommit
	if len(now.Commits.Nodes) > 0 {
		head = now.Commits.Nodes[0].Commit
	}
	changed := before.HeadRefOID != now.HeadRefOID
	if d.before == nil {
		changed = counts(head.CommittedDate, d.watch.From)
	}
	if !changed {
		return
	}
	d.add("commit", head.MessageHeadline, Change{
		Who:      cmp.Or(head.Author.User.Login, head.Author.Name),
		Happened: head.CommittedDate, Link: head.URL,
	})
}

// conflict notes that an open pull request can no longer be merged: GitHub
// names nobody and no time for it.
func (d *diff) conflict(before response.GitHubPullRequest) {
	if d.now.State != "OPEN" || d.now.Mergeable != "CONFLICTING" {
		return
	}
	known := []string{"MERGEABLE", "CONFLICTING"}
	if before.Mergeable == "MERGEABLE" ||
		!slices.Contains(known, before.Mergeable) &&
			d.now.CreatedAt.After(d.watch.Followed) {
		d.add("conflict", "", Change{})
	}
}

// end notes that the pull request was merged or closed. One that is not kept
// counts by the time of its closing; open again since, it was not.
func (d *diff) end(before response.GitHubPullRequest) {
	kind, over := finished[d.now.State]
	if !over {
		return
	}
	var closed response.GitHubClosedEvent
	if events := d.now.TimelineItems.Nodes; len(events) > 0 {
		closed = events[0]
	}
	changed := before.State != d.now.State
	if d.before == nil {
		changed = counts(closed.CreatedAt, d.watch.From)
	}
	if changed {
		d.add(kind, "", Change{
			Who: closed.Actor.Login, Happened: closed.CreatedAt,
			Link: closed.URL,
		})
	}
}
