package service

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
)

// issueDiff compares one issue as Linear answers it with how it was stored.
type issueDiff struct {
	now linear.Issue
	// before is nil for an issue that is not stored.
	before *linear.Issue
	// history is what Linear's history says since from, newest first.
	history []linear.Entry
	watched watched
	changes []store.Change
}

// issueDiffs returns what is to be compared of issues: each one once, those of
// the projects whose changes zk writes down. An issue in stored under another
// project counts as not stored: its row may be old, also for a project that is
// added again.
func issueDiffs(w watched, issues, stored []linear.Issue) []*issueDiff {
	before := map[string]*linear.Issue{}
	for _, i := range stored {
		if _, ok := w.from(i.Project.ID); ok {
			before[i.ID] = &i
		}
	}
	now := map[string]linear.Issue{}
	for _, i := range issues {
		now[i.ID] = i
	}
	var diffs []*issueDiff
	for _, id := range slices.Sorted(maps.Keys(now)) {
		i := now[id]
		if _, ok := w.from(i.Project.ID); ok {
			diffs = append(diffs,
				&issueDiff{now: i, before: before[id], watched: w})
		}
	}
	return diffs
}

// issueChanges returns what changed in the issues of diffs. It asks Linear who
// made the changes, when there is one to ask about.
func (f Flow) issueChanges(
	ctx context.Context, key string, diffs []*issueDiff,
) ([]store.Change, error) {
	var ask []string
	for _, d := range diffs {
		if d.asks() {
			ask = append(ask, d.now.ID)
		}
	}
	var histories map[string][]linear.Entry
	if len(ask) > 0 {
		var err error
		histories, err = f.linear.Histories(ctx, key, ask)
		if err != nil {
			return nil, err
		}
	}
	var changes []store.Change
	for _, d := range diffs {
		from, _ := d.watched.from(d.now.Project.ID)
		for _, e := range histories[d.now.ID] {
			if counts(e.CreatedAt, from) {
				d.history = append(d.history, e)
			}
		}
		changes = append(changes, d.compare()...)
	}
	return changes, nil
}

// asks reports whether the history is needed: for an issue that is not stored,
// and for a change of anything but a comment.
func (d *issueDiff) asks() bool {
	if d.before == nil {
		return true
	}
	probe := *d
	return slices.ContainsFunc(probe.compare(), func(c store.Change) bool {
		return c.Kind != "comment" && c.Kind != "comment edited"
	})
}

// compare returns the changes of the issue.
func (d *issueDiff) compare() []store.Change {
	d.changes = nil
	from, _ := d.watched.from(d.now.Project.ID)
	before := linear.Issue{}
	if d.before != nil {
		before = *d.before
	}
	d.arrival(before, from)
	d.fields(before)
	d.status(before, from)
	d.links(before)
	for _, r := range relationKinds {
		d.relations(r.kind, r.added, r.removed, r.of(before), r.of(d.now))
	}
	d.comments(before, from)
	return d.changes
}

// add notes a change of this kind, from was to is, made as by says. Without a
// link of its own it takes the issue's.
func (d *issueDiff) add(kind, was, is string, by store.Change) {
	by.Service, by.Item = store.Linear, d.now.ID
	by.Kind, by.Old, by.New = kind, was, is
	by.Noticed = d.watched.asked
	by.Link = cmp.Or(by.Link, d.now.URL)
	d.changes = append(d.changes, by)
}

// entry returns who made a change and when, from the newest entry of the
// history that match takes, and whether there is one. Without one, nobody and
// no time.
func (d *issueDiff) entry(
	match func(linear.Entry) bool,
) (store.Change, bool) {
	i := slices.IndexFunc(d.history, match)
	if i < 0 {
		return store.Change{}, false
	}
	e := d.history[i]
	return store.Change{
		Who:            cmp.Or(e.Actor.Name, e.BotActor.Name),
		ThroughProgram: e.SourceActor != nil, Happened: e.CreatedAt,
	}, true
}

// arrival notes a new issue, or one that moved into the project.
func (d *issueDiff) arrival(before linear.Issue, from time.Time) {
	now := d.now
	moved := d.before != nil && before.Project.ID != now.Project.ID
	if d.before == nil {
		if counts(now.CreatedAt, from) {
			d.add("created", "", now.Title, store.Change{
				Who: now.Creator.Name, Happened: now.CreatedAt,
			})
			return
		}
		moved = counts(now.AddedToProjectAt, from)
	}
	if !moved {
		return
	}
	by, _ := d.entry(func(e linear.Entry) bool {
		return e.ToProject.ID == now.Project.ID
	})
	by.Happened = now.AddedToProjectAt
	d.add("moved", before.Project.Name, now.Project.Name, by)
}

// fields notes the changes of the title, description, priority and milestone.
// On a stored issue each is noted when it differs; on one that is not, when the
// history says that it changed.
func (d *issueDiff) fields(before linear.Issue) {
	now := d.now
	for _, f := range []struct {
		kind, was, is string
		differs       bool
		changed       func(linear.Entry) bool
	}{
		{
			"title", before.Title, now.Title, before.Title != now.Title,
			func(e linear.Entry) bool {
				return e.ToTitle != "" && e.ToTitle == now.Title
			},
		},
		{
			"description", "", "", before.Description != now.Description,
			func(e linear.Entry) bool { return e.UpdatedDescription },
		},
		{
			"priority", before.PriorityLabel, now.PriorityLabel,
			before.PriorityLabel != now.PriorityLabel,
			func(e linear.Entry) bool { return e.ToPriority != nil },
		},
		{
			// A renamed milestone keeps its ID, and is no change of the issue.
			"milestone", before.ProjectMilestone.Name,
			now.ProjectMilestone.Name,
			before.ProjectMilestone.ID != now.ProjectMilestone.ID &&
				before.ProjectMilestone.Name != now.ProjectMilestone.Name,
			func(e linear.Entry) bool {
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
func (d *issueDiff) status(before linear.Issue, from time.Time) {
	now := d.now
	started := now.Since()
	changed := before.State.Name != now.State.Name &&
		(started.IsZero() || !started.Equal(before.Since()))
	if d.before == nil {
		// The first status starts as the issue is created.
		changed = counts(started, from) && started.After(now.CreatedAt)
	}
	if !changed {
		return
	}
	// An entry from before the stored status started is of an earlier change
	// to this one. Linear merges entries made close together, under the time of
	// the first, so the start of the new status is no such bound.
	by, _ := d.entry(func(e linear.Entry) bool {
		return e.ToState.Name == now.State.Name &&
			!e.CreatedAt.Before(before.Since())
	})
	by.Happened = started
	d.add("status", before.State.Name, now.State.Name, by)
}
