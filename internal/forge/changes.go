package forge

import (
	"cmp"
	"strings"
	"time"
)

// Change is one change of a pull request found by comparing what the remote
// service returned with what was kept.
type Change struct {
	// Item is the pull request's canonical key.
	Item string
	// Kind is what changed, and New to what.
	Kind, New string
	// Text is the whole of a long text that belongs to New, or "".
	Text string
	// Who made the change, or "" when the remote service names nobody.
	Who string
	// Happened is when, or zero when the remote service gives no time.
	Happened time.Time
	Link     string
}

var finishedKinds = map[PullRequestState]string{
	PullRequestMerged: "merged",
	PullRequestClosed: "closed",
}

type changeDiff struct {
	now     PullRequest
	before  *PullRequest
	watch   Watch
	changes []Change
}

// Changes returns what changed in came since kept. watched maps lower-case
// repository names to the time window from which changes count; repositories
// absent from watched are polled for the first time and yield no changes.
func Changes(
	kept, came []PullRequest, watched map[string]Watch,
) []Change {
	before := map[string]*PullRequest{}
	for _, p := range kept {
		if !p.data.CreatedAt.IsZero() {
			copyVal := p
			before[p.Key()] = &copyVal
		}
	}
	var all []Change
	for _, p := range came {
		watch, ok := watched[strings.ToLower(p.data.Repository)]
		if !ok {
			continue
		}
		d := changeDiff{now: p, before: before[p.Key()], watch: watch}
		all = append(all, d.compare()...)
	}
	return all
}

// KeepMergeable preserves each open pull request's previously known
// mergeability while the remote service reports MergeableUnknown.
func KeepMergeable(kept, came []PullRequest) {
	before := map[string]Mergeable{}
	for _, p := range kept {
		before[p.Key()] = p.data.Mergeable
	}
	for i, p := range came {
		known := before[p.Key()]
		if p.data.State == PullRequestOpen &&
			p.data.Mergeable == MergeableUnknown &&
			known != MergeableUnknown {
			came[i].data.Mergeable = known
		}
	}
}

func countsChange(at, from time.Time) bool {
	return !at.IsZero() && !at.Before(from)
}

func (d *changeDiff) compare() []Change {
	var before PullRequest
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

func (d *changeDiff) add(kind, is string, by Change) {
	by.Item = d.now.Key()
	by.Kind, by.New = kind, is
	by.Link = cmp.Or(by.Link, d.now.data.URL)
	d.changes = append(d.changes, by)
}

func (d *changeDiff) commits(before PullRequest) {
	now := d.now.data
	if d.before == nil && countsChange(now.CreatedAt, d.watch.From) {
		d.add("opened", now.Title, Change{
			Who: now.Author, Happened: now.CreatedAt,
		})
		return
	}
	var head CommitInput
	if len(now.Commits) > 0 {
		head = now.Commits[0].data
	}
	changed := before.data.Head != now.Head
	if d.before == nil {
		changed = countsChange(head.CommittedAt, d.watch.From)
	}
	if !changed {
		return
	}
	d.add("commit", head.Headline, Change{
		Who:      cmp.Or(head.AuthorLogin, head.AuthorName),
		Happened: head.CommittedAt, Link: head.URL,
	})
}

func (d *changeDiff) conflict(before PullRequest) {
	if d.now.data.State != PullRequestOpen ||
		d.now.data.Mergeable != MergeableConflicting {
		return
	}
	known := before.data.Mergeable == MergeableClean ||
		before.data.Mergeable == MergeableConflicting
	if before.data.Mergeable == MergeableClean ||
		(!known && d.now.data.CreatedAt.After(d.watch.Followed)) {
		d.add("conflict", "", Change{})
	}
}

func (d *changeDiff) end(before PullRequest) {
	kind, over := finishedKinds[d.now.data.State]
	if !over {
		return
	}
	var closed Closure
	if d.now.data.Closure != nil {
		closed = *d.now.data.Closure
	}
	changed := before.data.State != d.now.data.State
	if d.before == nil {
		changed = countsChange(closed.at, d.watch.From)
	}
	if changed {
		d.add(kind, "", Change{
			Who: closed.who, Happened: closed.at, Link: closed.url,
		})
	}
}
