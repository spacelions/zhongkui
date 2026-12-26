package linear

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"
)

// The most that a change keeps of a long text.
const (
	linesKept = 2
	runesKept = 200
)

// Change is one change of an issue, as a comparison of Linear's answer with
// the issue as it was stored finds it.
type Change struct {
	// Item is the issue's ID.
	Item string
	// Kind is what changed, and Old and New from what to what.
	Kind, Old, New string
	// Who made the change, or "" when Linear names nobody.
	Who string
	// ThroughProgram is whether Linear says that it came through one.
	ThroughProgram bool
	// Happened is when, or zero when Linear gives no time.
	Happened time.Time
	Link     string
}

// diff compares one issue as Linear answers it with how it was stored.
type diff struct {
	now Issue
	// before is nil for an issue that is not stored.
	before *Issue
	// history is what Linear's history says since from, newest first.
	history []Entry
	// from is the time from which a change of the issue counts.
	from    time.Time
	changes []Change
}

// diffs returns what is to be compared of issues: each one once, those of the
// projects in from. An issue in stored under another project counts as not
// stored: its row may be old, also for a project that is added again.
func diffs(stored, issues []Issue, from map[string]time.Time) []*diff {
	before := map[string]*Issue{}
	for _, i := range stored {
		if _, ok := from[i.Project.ID]; ok {
			before[i.ID] = &i
		}
	}
	now := map[string]Issue{}
	for _, i := range issues {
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

// historyNeeded returns the IDs of those of issues whose history is needed to
// say who made the changes: one that is not stored, and one with a change of
// anything but a comment. from is as in Look.
func historyNeeded(
	stored, issues []Issue, from map[string]time.Time,
) []string {
	var ids []string
	for _, d := range diffs(stored, issues, from) {
		if d.asks() {
			ids = append(ids, d.now.ID)
		}
	}
	return ids
}

// changesOf returns what changed in issues since they were stored as stored,
// with who and when from history, the entries of each issue's history by its
// ID, newest first. from is as in Look.
func changesOf(
	stored, issues []Issue, history map[string][]Entry,
	from map[string]time.Time,
) []Change {
	var changes []Change
	for _, d := range diffs(stored, issues, from) {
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

// asks reports whether the history is needed: for an issue that is not stored,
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
	before := Issue{}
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
func (d *diff) entry(match func(Entry) bool) (Change, bool) {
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
func (d *diff) arrival(before Issue) {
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
	by, _ := d.entry(func(e Entry) bool {
		return e.ToProject.ID == now.Project.ID
	})
	by.Happened = now.AddedToProjectAt
	d.add("moved", before.Project.Name, now.Project.Name, by)
}

// fields notes the changes of the title, description, priority and milestone.
// On a stored issue each is noted when it differs; on one that is not, when the
// history says that it changed.
func (d *diff) fields(before Issue) {
	now := d.now
	for _, f := range []struct {
		kind, was, is string
		differs       bool
		changed       func(Entry) bool
	}{
		{
			"title", before.Title, now.Title, before.Title != now.Title,
			func(e Entry) bool {
				return e.ToTitle != "" && e.ToTitle == now.Title
			},
		},
		{
			"description", "", "", before.Description != now.Description,
			func(e Entry) bool { return e.UpdatedDescription },
		},
		{
			"priority", before.PriorityLabel, now.PriorityLabel,
			before.PriorityLabel != now.PriorityLabel,
			func(e Entry) bool { return e.ToPriority != nil },
		},
		{
			// A renamed milestone keeps its ID, and is no change of the issue.
			"milestone", before.ProjectMilestone.Name,
			now.ProjectMilestone.Name,
			before.ProjectMilestone.ID != now.ProjectMilestone.ID &&
				before.ProjectMilestone.Name != now.ProjectMilestone.Name,
			func(e Entry) bool {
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
func (d *diff) status(before Issue) {
	now := d.now
	started := now.Since()
	changed := before.State.Name != now.State.Name &&
		(started.IsZero() || !started.Equal(before.Since()))
	if d.before == nil {
		// The first status starts as the issue is created.
		changed = counts(started, d.from) && started.After(now.CreatedAt)
	}
	if !changed {
		return
	}
	// An entry from before the stored status started is of an earlier change
	// to this one. Linear merges entries made close together, under the time of
	// the first, so the start of the new status is no such bound.
	by, _ := d.entry(func(e Entry) bool {
		return e.ToState.Name == now.State.Name &&
			!e.CreatedAt.Before(before.Since())
	})
	by.Happened = started
	d.add("status", before.State.Name, now.State.Name, by)
}
