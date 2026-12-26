package github

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// Change is one change of a pull request, as a comparison of GitHub's answer
// with the pull request as it was stored finds it.
type Change struct {
	// Item is the pull request's Key.
	Item string
	// Kind is what changed, and New to what.
	Kind, New string
	// Who made the change, or "" when GitHub names nobody.
	Who string
	// Happened is when, or zero when GitHub gives no time.
	Happened time.Time
	Link     string
}

// Watch is since when the changes of a repository count.
type Watch struct {
	// Followed is when zk began to write them down, and From the time from
	// which one counts at this look: that, or a later one.
	Followed, From time.Time
}

// The most that a change keeps of a long text.
const (
	linesKept = 2
	runesKept = 200
)

// finished are the states in which a pull request is over, with the kind of
// change that each gives.
var finished = map[string]string{"MERGED": "merged", "CLOSED": "closed"}

// diff compares one pull request as GitHub answers it with how it was stored.
type diff struct {
	now PullRequest
	// before is nil for one that is not stored.
	before  *PullRequest
	watch   Watch
	changes []Change
}

// changesOf returns what changed in pulls since they were stored as stored.
// watched is as in Look. A row without the time of its opening was written by a
// zk that did not keep what this compares, and counts as none. A pull request
// that GitHub no longer returns is its stored self with zk's own state, and
// gives no change.
func changesOf(
	stored, pulls []PullRequest, watched map[string]Watch,
) []Change {
	before := map[string]*PullRequest{}
	for _, p := range stored {
		if !p.CreatedAt.IsZero() {
			before[p.Key()] = &p
		}
	}
	var changes []Change
	for _, p := range pulls {
		watch, ok := watched[strings.ToLower(p.Repository.NameWithOwner)]
		if !ok {
			continue
		}
		d := diff{now: p, before: before[p.Key()], watch: watch}
		changes = append(changes, d.compare()...)
	}
	return changes
}

// counts reports whether at is a time that is given and not before from.
func counts(at, from time.Time) bool {
	return !at.IsZero() && !at.Before(from)
}

// firstLines returns the first two lines of text that have something in them,
// 200 characters at most.
func firstLines(text string) string {
	var lines []string
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
		if len(lines) == linesKept {
			break
		}
	}
	runes := []rune(strings.Join(lines, "\n"))
	return string(runes[:min(len(runes), runesKept)])
}

// compare returns the changes of the pull request.
func (d *diff) compare() []Change {
	before := PullRequest{}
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
	by.Item = d.now.Key()
	by.Kind, by.New = kind, is
	by.Link = cmp.Or(by.Link, d.now.URL)
	d.changes = append(d.changes, by)
}

// commits notes a new pull request, or else a new latest commit.
func (d *diff) commits(before PullRequest) {
	now := d.now
	if d.before == nil && counts(now.CreatedAt, d.watch.From) {
		d.add("opened", now.Title, Change{
			Who: now.Author.Login, Happened: now.CreatedAt,
		})
		return
	}
	var head Commit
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
func (d *diff) conflict(before PullRequest) {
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

// end notes that the pull request was merged or closed. One that is not stored
// counts by the time of its closing; open again since, it was not.
func (d *diff) end(before PullRequest) {
	kind, over := finished[d.now.State]
	if !over {
		return
	}
	var closed ClosedEvent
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
