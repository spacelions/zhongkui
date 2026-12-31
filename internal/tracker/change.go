package tracker

import (
	"cmp"
	"maps"
	"slices"
	"time"
)

// Vendor-neutral relation change kinds and actions.
const (
	RelationBlocks    = "blocks"
	RelationBlockedBy = "blocked by"
	RelationAdded     = "added"
	RelationRemoved   = "removed"
)

// Change is one change of an issue, found by comparing what an outside service
// returns now with what was kept.
type Change struct {
	// Item is the issue's ID.
	Item string
	// Kind is what changed, and Old and New from what to what.
	Kind, Old, New string
	// Text is the whole of a long text that belongs to New, or "".
	Text string
	// Who made the change, or "" when the outside service names nobody.
	Who string
	// ThroughProgram is whether the change came through a program.
	ThroughProgram bool
	// Happened is when, or zero when no time was given.
	Happened time.Time
	Link     string
}

// RelationChange describes one added or removed blocking relation.
type RelationChange struct {
	Kind       string
	Action     string
	Identifier string
}

// HistoryEntry is one vendor-neutral entry of an issue's change history.
type HistoryEntry struct {
	CreatedAt          time.Time
	Actor              string
	ThroughProgram     bool
	ToTitle            string
	DescriptionChanged bool
	PriorityChanged    bool
	MilestoneChanged   bool
	ToStateName        string
	ToProjectID        string
	AttachmentID       string
	RelationChanges    []RelationChange
}

// diff compares one issue as it is now with how it was kept.
type diff struct {
	now     Issue
	before  *Issue
	history []HistoryEntry
	from    time.Time
	changes []Change
}

// diffs returns what is to be compared of came: each issue once, those of the
// projects in from. An issue in kept under another project counts as not
// kept: its row may be old, also for a project that is added again.
func diffs(kept, came []Issue, from map[string]time.Time) []*diff {
	before := map[string]*Issue{}
	for _, i := range kept {
		if _, ok := from[i.Project().ID]; ok {
			copyIssue := i
			before[i.ID()] = &copyIssue
		}
	}
	now := map[string]Issue{}
	for _, i := range came {
		now[i.ID()] = i
	}
	var all []*diff
	for _, id := range slices.Sorted(maps.Keys(now)) {
		i := now[id]
		if since, ok := from[i.Project().ID]; ok {
			all = append(all, &diff{now: i, before: before[id], from: since})
		}
	}
	return all
}

// HistoryNeeded returns the IDs of those of came whose history is needed to
// say who made the changes: one that is not kept, and one with a change of
// anything but a comment. from has, by its ID, the time from which a change
// in each project counts; a project that it does not have gives no change.
func HistoryNeeded(kept, came []Issue, from map[string]time.Time) []string {
	var ids []string
	for _, d := range diffs(kept, came, from) {
		if d.asks() {
			ids = append(ids, d.now.ID())
		}
	}
	return ids
}

// Changes returns what changed in came since they were kept as kept, with who
// and when from history, the entries of each issue's history by its ID, newest
// first. from is as in HistoryNeeded.
func Changes(
	kept, came []Issue,
	history map[string][]HistoryEntry,
	from map[string]time.Time,
) []Change {
	var changed []Change
	for _, d := range diffs(kept, came, from) {
		for _, e := range history[d.now.ID()] {
			if counts(e.CreatedAt, d.from) {
				d.history = append(d.history, e)
			}
		}
		changed = append(changed, d.compare()...)
	}
	return changed
}

// counts reports whether at is a time that is given and not before from.
func counts(at, from time.Time) bool {
	return !at.IsZero() && !at.Before(from)
}

// asks reports whether the history is needed: for an issue that is not kept,
// and for a change of anything but a comment.
func (d *diff) asks() bool {
	if d.before == nil {
		return true
	}
	probe := *d
	return slices.ContainsFunc(probe.compare(), func(c Change) bool {
		return c.Kind != "comment" && c.Kind != "comment edited"
	})
}

// compare returns the changes of the issue.
func (d *diff) compare() []Change {
	d.changes = nil
	var before Issue
	if d.before != nil {
		before = *d.before
	}
	d.arrival(before)
	d.fields(before)
	d.status(before)
	d.links(before)
	for _, r := range relationKinds {
		d.relations(r.kind, r.of(before), r.of(d.now))
	}
	d.comments(before)
	return d.changes
}

// add notes a change of this kind, from was to is, made as by says. Without a
// link of its own it takes the issue's.
func (d *diff) add(kind, was, is string, by Change) {
	by.Item = d.now.ID()
	by.Kind, by.Old, by.New = kind, was, is
	by.Link = cmp.Or(by.Link, d.now.URL())
	d.changes = append(d.changes, by)
}

// entry returns who made a change and when, from the newest entry of the
// history that match takes, and whether there is one.
func (d *diff) entry(match func(HistoryEntry) bool) (Change, bool) {
	i := slices.IndexFunc(d.history, match)
	if i < 0 {
		return Change{}, false
	}
	e := d.history[i]
	return Change{
		Who: e.Actor, ThroughProgram: e.ThroughProgram, Happened: e.CreatedAt,
	}, true
}
