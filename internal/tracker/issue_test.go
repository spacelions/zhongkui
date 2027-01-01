package tracker

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestNewIssueValidationAndImmutability(t *testing.T) {
	for _, id := range []string{"", " ", "\t\n"} {
		got, err := NewIssue(IssueFields{ID: id})
		if !errors.Is(err, ErrIssue) || !got.IsZero() {
			t.Errorf("NewIssue(%q) = (%+v, %v); want ErrIssue", id, got, err)
		}
	}
	for want, f := range map[string]IssueFields{
		"invalid issue: ID holds a NUL byte": {ID: "i1\x00x", Identifier: "SPA-1"},
		"invalid issue: identifier holds a NUL byte": {
			ID: "i1", Identifier: "SPA-1\x00",
		},
		"invalid issue: project ID holds a NUL byte": {
			ID: "i1", Identifier: "SPA-1", Project: Project{ID: "\x00p1"},
		},
	} {
		got, err := NewIssue(f)
		if !errors.Is(err, ErrIssue) || err.Error() != want || !got.IsZero() {
			t.Errorf("NewIssue: %v, zero %v; want %q", err, got.IsZero(), want)
		}
	}
	var zero Issue
	if !zero.IsZero() || zero.ID() != "" || !zero.Since().IsZero() ||
		zero.Closed() != ClosedNone || !zero.WithArchivedAt(time.Now()).IsZero() {
		t.Errorf("zero Issue = %+v", zero)
	}

	t1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	t3 := t2.Add(time.Hour)
	history := []StateChange{{StartedAt: t2}, {StartedAt: t1}}
	links := []Link{{Text: "blocks", Identifier: "SPA-2", Blocks: true}}
	linkedFrom := []Link{{Text: "related", Identifier: "SPA-3"}}
	attachments := []Attachment{{ID: "a1", URL: "https://example.com/1", PullRequest: true}}
	comments := []Comment{{ID: "c1", Body: "hi", ThroughProgram: true}}
	cut := []List{ListComments}

	iss, err := NewIssue(IssueFields{
		ID: "i1", Identifier: "SPA-1", Title: "T", URL: "https://example.com/i1",
		Description: "D", Priority: "High",
		State:     State{Name: "In Progress", TypeText: "started"},
		Project:   Project{ID: "p1", Name: "P"},
		Milestone: Milestone{ID: "m1", Name: "M"},
		Creator:   "Ada", CreatedAt: t1, AddedToProjectAt: t2,
		History: history, Links: links, LinkedFrom: linkedFrom,
		Attachments: attachments, Comments: comments, CutShort: cut,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Mutating caller slices must not affect iss.
	history[0].StartedAt = t1
	links[0].Identifier = "MUT"
	linkedFrom[0].Identifier = "MUT"
	attachments[0].ID = "MUT"
	comments[0].ID = "MUT"
	cut[0] = ListHistory

	// Mutating getter results must not affect iss.
	gotHistory := iss.History()
	gotHistory[0].StartedAt = t1
	gotLinks := iss.Links()
	gotLinks[0].Identifier = "MUT"
	gotLinkedFrom := iss.LinkedFrom()
	gotLinkedFrom[0].Identifier = "MUT"
	gotAttachments := iss.Attachments()
	gotAttachments[0].ID = "MUT"
	gotComments := iss.Comments()
	gotComments[0].ID = "MUT"
	gotCut := iss.CutShort()
	gotCut[0] = ListHistory

	archived := iss.WithArchivedAt(t3)
	finished, err := NewIssue(IssueFields{
		ID: "i2", State: State{Finished: true}, ArchivedAt: t3,
	})
	if err != nil {
		t.Fatal(err)
	}

	if iss.IsZero() || iss.ID() != "i1" || iss.Identifier() != "SPA-1" ||
		iss.Title() != "T" || iss.URL() != "https://example.com/i1" ||
		iss.Description() != "D" || iss.Priority() != "High" ||
		iss.State() != (State{Name: "In Progress", TypeText: "started"}) ||
		iss.Project() != (Project{ID: "p1", Name: "P"}) ||
		iss.Milestone() != (Milestone{ID: "m1", Name: "M"}) ||
		iss.Creator() != "Ada" || !iss.CreatedAt().Equal(t1) ||
		!iss.AddedToProjectAt().Equal(t2) || !iss.ArchivedAt().IsZero() ||
		!iss.Since().Equal(t2) || iss.Closed() != ClosedNone ||
		archived.Closed() != ClosedArchived || !archived.ArchivedAt().Equal(t3) ||
		finished.Closed() != ClosedFinished ||
		!slices.Equal(iss.Links(), []Link{{Text: "blocks", Identifier: "SPA-2", Blocks: true}}) ||
		!slices.Equal(iss.LinkedFrom(), []Link{{Text: "related", Identifier: "SPA-3"}}) ||
		!slices.Equal(iss.Attachments(), []Attachment{{ID: "a1", URL: "https://example.com/1", PullRequest: true}}) ||
		!slices.Equal(iss.Comments(), []Comment{{ID: "c1", Body: "hi", ThroughProgram: true}}) ||
		!slices.Equal(iss.CutShort(), []List{ListComments}) ||
		!iss.History()[0].StartedAt.Equal(t2) {
		t.Errorf("unexpected issue values after mutation: %+v", iss)
	}
}

func TestSinceUnordered(t *testing.T) {
	d1 := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	d2 := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	d3 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	iss, err := NewIssue(IssueFields{
		ID: "i1",
		History: []StateChange{
			{StartedAt: d1},
			{StartedAt: d2},
			{StartedAt: d3},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !iss.Since().Equal(d2) {
		t.Errorf("Since() = %v, want %v", iss.Since(), d2)
	}
	empty, err := NewIssue(IssueFields{ID: "i2"})
	if err != nil {
		t.Fatal(err)
	}
	if !empty.Since().IsZero() {
		t.Errorf("empty Since() = %v, want zero", empty.Since())
	}
}
