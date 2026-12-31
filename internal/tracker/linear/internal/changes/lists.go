package changes

import (
	"maps"
	"regexp"
	"slices"

	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/issue"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/response"
)

// The changes of an issue's lists: its links, its relations and its comments.

// pullRequestLink is a link on an issue that is a pull request.
var pullRequestLink = regexp.MustCompile(
	`^https://github\.com/[\w.-]+/[\w.-]+/pull/[0-9]+$`,
)

// relationKinds are the kinds of change of the relations of type blocks: for
// each, the list of an issue that holds them, and Linear's codes for one that
// was added and one that was removed.
var relationKinds = []struct {
	kind, added, removed string
	of                   func(response.LinearIssue) []string
}{
	{"blocks", "ax", "rx", blocks},
	{"blocked by", "ab", "rb", blockedBy},
}

// links notes each pull request that was linked or unlinked. Linear keeps no
// record of an unlinking.
func (d *diff) links(before response.LinearIssue) {
	was := slices.Collect(maps.Keys(linked(before)))
	ids := linked(d.now)
	is := slices.Collect(maps.Keys(ids))
	added := missing(is, was)
	if d.before == nil {
		added = slices.Sorted(maps.Keys(ids))
	}
	for _, url := range added {
		by, found := d.entry(func(e response.LinearHistoryEntry) bool {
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

// linked returns the ID of each link of i that is a pull request, by its URL.
func linked(i response.LinearIssue) map[string]string {
	ids := map[string]string{}
	for _, a := range i.Attachments.Nodes {
		if pullRequestLink.MatchString(a.URL) {
			ids[a.URL] = a.ID
		}
	}
	return ids
}

// blocks returns the issues that i blocks.
func blocks(i response.LinearIssue) []string {
	var others []string
	for _, r := range i.Relations.Nodes {
		if r.Type == "blocks" {
			others = append(others, r.RelatedIssue.Identifier)
		}
	}
	return others
}

// blockedBy returns the issues that block i.
func blockedBy(i response.LinearIssue) []string {
	var others []string
	for _, r := range i.InverseRelations.Nodes {
		if r.Type == "blocks" {
			others = append(others, r.Issue.Identifier)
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

// relations notes the changes of one kind of relation, from the issues was to
// those of is. The codes added and removed are Linear's for them.
func (d *diff) relations(kind, added, removed string, was, is []string) {
	note := func(other, code string) {
		by, _ := d.entry(relationChange(other, code))
		if code == added {
			d.add(kind, "", other, by)
		} else {
			d.add(kind, other, "", by)
		}
	}
	if d.before != nil {
		for _, other := range missing(is, was) {
			note(other, added)
		}
		for _, other := range missing(was, is) {
			note(other, removed)
		}
		return
	}
	// Of an issue that is not kept, the newest entry for each other one says
	// what became of the relation.
	seen := map[string]bool{}
	for _, e := range d.history {
		for _, c := range e.RelationChanges {
			if (c.Type == added || c.Type == removed) && !seen[c.Identifier] {
				seen[c.Identifier] = true
				note(c.Identifier, c.Type)
			}
		}
	}
}

// relationChange matches an entry that did to other's relation what code says.
func relationChange(
	other, code string,
) func(response.LinearHistoryEntry) bool {
	return func(e response.LinearHistoryEntry) bool {
		for _, c := range e.RelationChanges {
			if c.Identifier == other && c.Type == code {
				return true
			}
		}
		return false
	}
}

// comments notes each comment that was posted or edited. Linear's history has
// no entry for them: the comment says who and when.
func (d *diff) comments(before response.LinearIssue) {
	kept := map[string]response.LinearComment{}
	for _, c := range before.Comments.Nodes {
		kept[c.ID] = c
	}
	for _, c := range d.now.Comments.Nodes {
		old, there := kept[c.ID]
		by := Change{
			Text: c.Body, Who: issue.Author(c),
			ThroughProgram: c.SourceActor != nil, Link: c.URL,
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
