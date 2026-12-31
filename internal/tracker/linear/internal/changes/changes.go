// Package changes says what changed in issues since the last poll, by
// comparing what Linear returns now with what was kept, and which issues need
// their history for that.
package changes

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/issue"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/response"
)

// Change is one change of an issue, as a comparison of what Linear returns
// with the issue as it was kept finds it.
type Change struct {
	// Item is the issue's ID.
	Item string
	// Kind is what changed, and Old and New from what to what.
	Kind, Old, New string
	// Text is the whole of a long text that belongs to New, or "".
	Text string
	// Who made the change, or "" when Linear names nobody.
	Who string
	// ThroughProgram is whether Linear says that it came through one.
	ThroughProgram bool
	// Happened is when, or zero when Linear gives no time.
	Happened time.Time
	Link     string
}

// diff compares one issue as Linear returns it with how it was kept.
type diff struct {
	now response.LinearIssue
	// before is nil for an issue that is not kept.
	before *response.LinearIssue
	// history is what Linear's history says since from, newest first.
	history []response.LinearHistoryEntry
	// from is the time from which a change of the issue counts.
	from    time.Time
	changes []Change
}

// diffs returns what is to be compared of came: each issue once, those of the
// projects in from. An issue in kept under another project counts as not
// kept: its row may be old, also for a project that is added again.
func diffs(
	kept, came []response.LinearIssue, from map[string]time.Time,
) []*diff {
	before := map[string]*response.LinearIssue{}
	for _, i := range kept {
		if _, ok := from[i.Project.ID]; ok {
			before[i.ID] = &i
		}
	}
	now := map[string]response.LinearIssue{}
	for _, i := range came {
		now[i.ID] = i
	}
	var all []*diff
	for _, id := range slices.Sorted(maps.Keys(now)) {
		i := now[id]
		if since, ok := from[i.Project.ID]; ok {
			all = append(all, &diff{now: i, before: before[id], from: since})
		}
	}
	return all
}

// HistoryNeeded returns the IDs of those of came whose history is needed to
// say who made the changes: one that is not kept, and one with a change of
// anything but a comment. from has, by its ID, the time from which a change
// in each project counts; a project that it does not have gives no change.
func HistoryNeeded(
	kept, came []response.LinearIssue, from map[string]time.Time,
) []string {
	var ids []string
	for _, d := range diffs(kept, came, from) {
		if d.asks() {
			ids = append(ids, d.now.ID)
		}
	}
	return ids
}

// Of returns what changed in came since they were kept as kept, with who and
// when from history, the entries of each issue's history by its ID, newest
// first. from is as in HistoryNeeded.
func Of(
	kept, came []response.LinearIssue,
	history map[string][]response.LinearHistoryEntry,
	from map[string]time.Time,
) []Change {
	var changes []Change
	for _, d := range diffs(kept, came, from) {
		for _, e := range history[d.now.ID] {
			if counts(e.CreatedAt, d.from) {
				d.history = append(d.history, e)
			}
		}
		changes = append(changes, d.compare()...)
	}
	return changes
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
	before := response.LinearIssue{}
	if d.before != nil {
		before = *d.before
	}
	d.arrival(before)
	d.fields(before)
	d.status(before)
	d.links(before)
	for _, r := range relationKinds {
		d.relations(r.kind, r.added, r.removed, r.of(before), r.of(d.now))
	}
	d.comments(before)
	return d.changes
}

// add notes a change of this kind, from was to is, made as by says. Without a
// link of its own it takes the issue's.
func (d *diff) add(kind, was, is string, by Change) {
	by.Item = d.now.ID
	by.Kind, by.Old, by.New = kind, was, is
	by.Link = cmp.Or(by.Link, d.now.URL)
	d.changes = append(d.changes, by)
}

// entry returns who made a change and when, from the newest entry of the
// history that match takes, and whether there is one. Without one, nobody and
// no time.
func (d *diff) entry(
	match func(response.LinearHistoryEntry) bool,
) (Change, bool) {
	i := slices.IndexFunc(d.history, match)
	if i < 0 {
		return Change{}, false
	}
	e := d.history[i]
	return Change{
		Who:            cmp.Or(e.Actor.Name, e.BotActor.Name),
		ThroughProgram: e.SourceActor != nil, Happened: e.CreatedAt,
	}, true
}

// arrival notes a new issue, or one that moved into the project.
func (d *diff) arrival(before response.LinearIssue) {
	now := d.now
	moved := d.before != nil && before.Project.ID != now.Project.ID
	if d.before == nil {
		if counts(now.CreatedAt, d.from) {
			d.add("created", "", now.Title, Change{
				Who: now.Creator.Name, Happened: now.CreatedAt,
			})
			return
		}
		moved = counts(now.AddedToProjectAt, d.from)
	}
	if !moved {
		return
	}
	by, _ := d.entry(func(e response.LinearHistoryEntry) bool {
		return e.ToProject.ID == now.Project.ID
	})
	by.Happened = now.AddedToProjectAt
	d.add("moved", before.Project.Name, now.Project.Name, by)
}

// fields notes the changes of the title, description, priority and milestone.
// On a kept issue each is noted when it differs; on one that is not, when the
// history says that it changed.
func (d *diff) fields(before response.LinearIssue) {
	now := d.now
	for _, f := range []struct {
		kind, was, is string
		differs       bool
		changed       func(response.LinearHistoryEntry) bool
	}{
		{
			"title", before.Title, now.Title, before.Title != now.Title,
			func(e response.LinearHistoryEntry) bool {
				return e.ToTitle != "" && e.ToTitle == now.Title
			},
		},
		{
			"description", "", "", before.Description != now.Description,
			func(e response.LinearHistoryEntry) bool {
				return e.UpdatedDescription
			},
		},
		{
			"priority", before.PriorityLabel, now.PriorityLabel,
			before.PriorityLabel != now.PriorityLabel,
			func(e response.LinearHistoryEntry) bool {
				return e.ToPriority != nil
			},
		},
		{
			// A renamed milestone keeps its ID, and is no change of the issue.
			"milestone", before.ProjectMilestone.Name,
			now.ProjectMilestone.Name,
			before.ProjectMilestone.ID != now.ProjectMilestone.ID &&
				before.ProjectMilestone.Name != now.ProjectMilestone.Name,
			func(e response.LinearHistoryEntry) bool {
				return e.FromProjectMilestone != nil ||
					e.ToProjectMilestone != nil
			},
		},
	} {
		by, found := d.entry(f.changed)
		if d.before != nil && f.differs || d.before == nil && found {
			d.add(f.kind, f.was, f.is, by)
		}
	}
}

// status notes a change of the status, at the time from Linear's history of
// statuses: the time of the history's entry can be later.
func (d *diff) status(before response.LinearIssue) {
	now := d.now
	started := issue.Since(now)
	changed := before.State.Name != now.State.Name &&
		(started.IsZero() || !started.Equal(issue.Since(before)))
	if d.before == nil {
		// The first status starts as the issue is created.
		changed = counts(started, d.from) && started.After(now.CreatedAt)
	}
	if !changed {
		return
	}
	// An entry from before the kept status started is of an earlier change
	// to this one. Linear merges entries made close together, under the time of
	// the first, so the start of the new status is no such bound.
	by, _ := d.entry(func(e response.LinearHistoryEntry) bool {
		return e.ToState.Name == now.State.Name &&
			!e.CreatedAt.Before(issue.Since(before))
	})
	by.Happened = started
	d.add("status", before.State.Name, now.State.Name, by)
}
