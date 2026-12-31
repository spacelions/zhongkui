package tracker

import (
	"maps"
	"slices"
)

// relationKinds lists the blocking relations compared across snapshots.
var relationKinds = []struct {
	kind string
	of   func(Issue) []string
}{
	{RelationBlocks, blocks},
	{RelationBlockedBy, blockedBy},
}

// arrival notes a new issue, or one that moved into the project.
func (d *diff) arrival(before Issue) {
	now := d.now
	moved := d.before != nil && before.Project().ID != now.Project().ID
	if d.before == nil {
		if counts(now.CreatedAt(), d.from) {
			d.add("created", "", now.Title(), Change{
				Who: now.Creator(), Happened: now.CreatedAt(),
			})
			return
		}
		moved = counts(now.AddedToProjectAt(), d.from)
	}
	if !moved {
		return
	}
	by, _ := d.entry(func(e HistoryEntry) bool {
		return e.ToProjectID == now.Project().ID
	})
	by.Happened = now.AddedToProjectAt()
	d.add("moved", before.Project().Name, now.Project().Name, by)
}

// fields notes the changes of the title, description, priority and milestone.
// On a kept issue each is noted when it differs; on one that is not, when the
// history says that it changed.
func (d *diff) fields(before Issue) {
	now := d.now
	for _, f := range []struct {
		kind, was, is string
		differs       bool
		changed       func(HistoryEntry) bool
	}{
		{
			"title", before.Title(), now.Title(),
			before.Title() != now.Title(),
			func(e HistoryEntry) bool {
				return e.ToTitle != "" && e.ToTitle == now.Title()
			},
		},
		{
			"description", "", "",
			before.Description() != now.Description(),
			func(e HistoryEntry) bool { return e.DescriptionChanged },
		},
		{
			"priority", before.Priority(), now.Priority(),
			before.Priority() != now.Priority(),
			func(e HistoryEntry) bool { return e.PriorityChanged },
		},
		{
			// A renamed milestone keeps its ID, and is no change of the issue.
			"milestone", before.Milestone().Name, now.Milestone().Name,
			before.Milestone().ID != now.Milestone().ID &&
				before.Milestone().Name != now.Milestone().Name,
			func(e HistoryEntry) bool { return e.MilestoneChanged },
		},
	} {
		by, found := d.entry(f.changed)
		if d.before != nil && f.differs || d.before == nil && found {
			d.add(f.kind, f.was, f.is, by)
		}
	}
}

// status notes a change of the status, at the time from the issue's status
// history: the time of the history entry can be later.
func (d *diff) status(before Issue) {
	now := d.now
	started := now.Since()
	changed := before.State().Name != now.State().Name &&
		(started.IsZero() || !started.Equal(before.Since()))
	if d.before == nil {
		// The first status starts as the issue is created.
		changed = counts(started, d.from) && started.After(now.CreatedAt())
	}
	if !changed {
		return
	}
	// An entry from before the kept status started is of an earlier change to
	// this one. Merged entries share the time of the first, so the start of
	// the new status is no such bound.
	by, _ := d.entry(func(e HistoryEntry) bool {
		return e.ToStateName == now.State().Name &&
			!e.CreatedAt.Before(before.Since())
	})
	by.Happened = started
	d.add("status", before.State().Name, now.State().Name, by)
}

// links notes each pull request that was linked or unlinked.
func (d *diff) links(before Issue) {
	was := slices.Collect(maps.Keys(linked(before)))
	ids := linked(d.now)
	is := slices.Collect(maps.Keys(ids))
	added := missing(is, was)
	if d.before == nil {
		added = slices.Sorted(maps.Keys(ids))
	}
	for _, url := range added {
		by, found := d.entry(func(e HistoryEntry) bool {
			return e.AttachmentID != "" && e.AttachmentID == ids[url]
		})
		if d.before != nil || found {
			d.add("pull request", "", url, by)
		}
	}
	for _, url := range missing(was, is) {
		d.add("pull request", url, "", Change{})
	}
}

// linked returns the ID of each attachment on i that is a pull request, by URL.
func linked(i Issue) map[string]string {
	ids := map[string]string{}
	for _, a := range i.Attachments() {
		if a.PullRequest {
			ids[a.URL] = a.ID
		}
	}
	return ids
}

// blocks returns the identifiers of issues that i blocks.
func blocks(i Issue) []string {
	var others []string
	for _, r := range i.Links() {
		if r.Blocks {
			others = append(others, r.Identifier)
		}
	}
	return others
}

// blockedBy returns the identifiers of issues that block i.
func blockedBy(i Issue) []string {
	var others []string
	for _, r := range i.LinkedFrom() {
		if r.Blocks {
			others = append(others, r.Identifier)
		}
	}
	return others
}

// missing returns those of a that b does not have, each once, in order.
func missing(a, b []string) []string {
	rest := slices.DeleteFunc(slices.Clone(a), func(s string) bool {
		return slices.Contains(b, s)
	})
	slices.Sort(rest)
	return slices.Compact(rest)
}

// relations notes the changes of one kind of relation, from was to is.
func (d *diff) relations(kind string, was, is []string) {
	note := func(other, action string) {
		by, _ := d.entry(relationChange(kind, other, action))
		if action == RelationAdded {
			d.add(kind, "", other, by)
		} else {
			d.add(kind, other, "", by)
		}
	}
	if d.before != nil {
		for _, other := range missing(is, was) {
			note(other, RelationAdded)
		}
		for _, other := range missing(was, is) {
			note(other, RelationRemoved)
		}
		return
	}
	// For an issue that is not kept, the newest entry for each other issue
	// says what became of the relation.
	seen := map[string]bool{}
	for _, e := range d.history {
		for _, c := range e.RelationChanges {
			if c.Kind == kind &&
				(c.Action == RelationAdded || c.Action == RelationRemoved) &&
				!seen[c.Identifier] {
				seen[c.Identifier] = true
				note(c.Identifier, c.Action)
			}
		}
	}
}

// relationChange matches an entry with the given kind, target, and action.
func relationChange(kind, other, action string) func(HistoryEntry) bool {
	return func(e HistoryEntry) bool {
		return slices.ContainsFunc(e.RelationChanges, func(c RelationChange) bool {
			return c.Kind == kind && c.Identifier == other && c.Action == action
		})
	}
}

// comments notes each comment that was posted or edited.
func (d *diff) comments(before Issue) {
	kept := map[string]Comment{}
	for _, c := range before.Comments() {
		kept[c.ID] = c
	}
	for _, c := range d.now.Comments() {
		old, there := kept[c.ID]
		by := Change{
			Text: c.Body, Who: c.Author,
			ThroughProgram: c.ThroughProgram, Link: c.URL,
		}
		switch {
		case !there && counts(c.CreatedAt, d.from):
			by.Happened = c.CreatedAt
			d.add("comment", "", "", by)
		case counts(c.EditedAt, d.from) && !old.EditedAt.Equal(c.EditedAt):
			by.Happened = c.EditedAt
			d.add("comment edited", "", "", by)
		}
	}
}
