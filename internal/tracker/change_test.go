package tracker

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// The time from which the changes of these tests count, and times about it.
var (
	tFrom   = time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	tBefore = tFrom.Add(-time.Second)
	tAfter  = tFrom.Add(time.Second)
	tLater  = tFrom.Add(time.Hour)
)

// mustTestIssue builds an Issue for project p unless fields override it.
func mustTestIssue(t *testing.T, f IssueFields) Issue {
	t.Helper()
	if f.ID == "" {
		f.ID = "i"
	}
	if f.Project.ID == "" {
		f.Project = Project{ID: "p", Name: "one"}
	}
	iss, err := NewIssue(f)
	if err != nil {
		t.Fatal(err)
	}
	return iss
}

// said returns each change as its kind, what from and to with the long text,
// who and when.
func said(changed []Change) []string {
	var all []string
	for _, c := range changed {
		when := ""
		if !c.Happened.IsZero() {
			when = c.Happened.UTC().Format(time.RFC3339)
		}
		all = append(all, strings.Join(
			[]string{c.Kind, c.Old, c.New + c.Text, c.Who, when}, "|",
		))
	}
	return all
}

// compared returns the changes of an issue across projects p and q since tFrom.
func compared(t *testing.T, before *IssueFields, now IssueFields, history []HistoryEntry) []string {
	t.Helper()
	var kept []Issue
	if before != nil {
		kept = append(kept, mustTestIssue(t, *before))
	}
	iss := mustTestIssue(t, now)
	entries := map[string][]HistoryEntry{}
	if history != nil {
		entries[iss.ID()] = history
	}
	return said(Changes(kept, []Issue{iss}, entries, map[string]time.Time{"p": tFrom, "q": tFrom}))
}

// TestIssueRules checks the domain change-detection rules on their own.
func TestIssueRules(t *testing.T) {
	fromStr := tFrom.Format(time.RFC3339)
	afterStr := tAfter.Format(time.RFC3339)
	laterStr := tLater.Format(time.RFC3339)

	withComment := func(created, edited time.Time) IssueFields {
		return IssueFields{Comments: []Comment{{ID: "c", Body: "b", CreatedAt: created, EditedAt: edited}}}
	}
	withStatus := func(name string, started time.Time) IssueFields {
		return IssueFields{
			State:   State{Name: name},
			History: []StateChange{{StartedAt: started}},
		}
	}
	ptr := func(f IssueFields) *IssueFields { return &f }
	doneEntry := []HistoryEntry{{CreatedAt: tLater, Actor: "Ada", ToStateName: "Done"}}
	earlier := HistoryEntry{CreatedAt: tFrom, Actor: "Bo", ToStateName: "Todo"}
	newest := HistoryEntry{CreatedAt: tLater, Actor: "Ada", ToStateName: "Todo"}

	for name, c := range map[string]struct {
		was     *IssueFields
		is      IssueFields
		history []HistoryEntry
		want    []string
	}{
		"both moves to a status are there": {
			ptr(withStatus("Doing", tAfter)), withStatus("Todo", tLater),
			[]HistoryEntry{newest, earlier},
			[]string{"status|Doing|Todo|Ada|" + laterStr},
		},
		"only the earlier move to a status is there": {
			ptr(withStatus("Doing", tAfter)), withStatus("Todo", tLater),
			[]HistoryEntry{earlier},
			[]string{"status|Doing|Todo||" + laterStr},
		},
		"a comment just before": {
			ptr(IssueFields{}), withComment(tBefore, time.Time{}), nil, nil,
		},
		"a comment at the time": {
			ptr(IssueFields{}), withComment(tFrom, time.Time{}), nil,
			[]string{"comment||b||" + fromStr},
		},
		"written and edited between two polls": {
			ptr(IssueFields{}), withComment(tAfter, tLater), nil,
			[]string{"comment||b||" + afterStr},
		},
		"an old one edited": {
			ptr(withComment(tBefore, time.Time{})), withComment(tBefore, tAfter), nil,
			[]string{"comment edited||b||" + afterStr},
		},
		"an edit that was seen": {
			ptr(withComment(tBefore, tAfter)), withComment(tBefore, tAfter), nil, nil,
		},
		"an old one edited before": {
			ptr(withComment(tBefore, time.Time{})), withComment(tBefore, tBefore), nil, nil,
		},
		"a new issue just before": {
			nil, IssueFields{CreatedAt: tBefore}, nil, nil,
		},
		"a new issue": {
			nil,
			IssueFields{
				CreatedAt: tFrom, AddedToProjectAt: tAfter,
				State: State{Name: "Todo"}, History: []StateChange{{StartedAt: tFrom}},
			},
			nil,
			[]string{"created||||" + fromStr},
		},
		"moved into the project just before": {
			nil, IssueFields{CreatedAt: tBefore, AddedToProjectAt: tBefore}, nil, nil,
		},
		"moved between followed projects": {
			ptr(IssueFields{Project: Project{ID: "q", Name: "two"}}),
			IssueFields{AddedToProjectAt: tAfter},
			nil,
			[]string{"moved|two|one||" + afterStr},
		},
		"stored under a project that is not followed": {
			ptr(IssueFields{Title: "a", Project: Project{ID: "x", Name: "x"}}),
			IssueFields{Title: "b"},
			nil, nil,
		},
		"a status with a later entry": {
			ptr(withStatus("Todo", tBefore)), withStatus("Done", tAfter), doneEntry,
			[]string{"status|Todo|Done|Ada|" + afterStr},
		},
		"a status with a later entry, not stored": {
			nil,
			IssueFields{
				CreatedAt: tBefore, State: State{Name: "Done"},
				History: []StateChange{{StartedAt: tAfter}},
			},
			doneEntry,
			[]string{"status||Done|Ada|" + afterStr},
		},
		"a status from before, not stored": {
			nil, IssueFields{
				CreatedAt: tBefore, State: State{Name: "Done"},
				History: []StateChange{{StartedAt: tBefore}},
			}, nil, nil,
		},
		"a description": {
			ptr(IssueFields{Description: "a"}),
			IssueFields{Description: "b"},
			nil,
			[]string{"description||||"},
		},
		"a priority and a milestone": {
			ptr(IssueFields{Priority: "Low", Milestone: Milestone{ID: "m", Name: "M1"}}),
			IssueFields{Priority: "High", Milestone: Milestone{ID: "n", Name: "M2"}},
			nil,
			[]string{"priority|Low|High||", "milestone|M1|M2||"},
		},
		"a link that was removed": {
			ptr(IssueFields{Attachments: []Attachment{
				{URL: "https://example.invalid/o/r/pull/1", PullRequest: true},
			}}),
			IssueFields{},
			nil,
			[]string{"pull request|https://example.invalid/o/r/pull/1|||"},
		},
		"blocked by another issue": {
			ptr(IssueFields{}),
			IssueFields{LinkedFrom: []Link{{Text: "blocks", Identifier: "S-1", Blocks: true}}},
			nil,
			[]string{"blocked by||S-1||"},
		},
		"no longer blocked by another issue": {
			ptr(IssueFields{LinkedFrom: []Link{{Text: "blocks", Identifier: "S-1", Blocks: true}}}),
			IssueFields{},
			[]HistoryEntry{{
				CreatedAt: tAfter, Actor: "Ada",
				RelationChanges: []RelationChange{{Kind: RelationBlockedBy, Action: RelationRemoved, Identifier: "S-1"}},
			}},
			[]string{"blocked by|S-1||Ada|" + afterStr},
		},
		"a renamed status": {
			ptr(withStatus("Todo", tBefore)), withStatus("To do", tBefore), nil, nil,
		},
		"a status without a start": {
			ptr(IssueFields{State: State{Name: "Todo"}}),
			IssueFields{State: State{Name: "Done"}},
			nil,
			[]string{"status|Todo|Done||"},
		},
		"a renamed milestone": {
			ptr(IssueFields{Milestone: Milestone{ID: "m", Name: "M1"}}),
			IssueFields{Milestone: Milestone{ID: "m", Name: "M one"}},
			nil, nil,
		},
		"a milestone that got its ID": {
			ptr(IssueFields{Milestone: Milestone{Name: "M1"}}),
			IssueFields{Milestone: Milestone{ID: "m", Name: "M1"}},
			nil, nil,
		},
		"links that are no pull requests": {
			ptr(IssueFields{}),
			IssueFields{Attachments: []Attachment{
				{URL: "https://example.invalid/a", PullRequest: false},
				{URL: "https://example.invalid/b", PullRequest: false},
			}},
			nil, nil,
		},
		"a change that the history does not know": {
			ptr(IssueFields{Title: "a"}),
			IssueFields{Title: "b"},
			nil,
			[]string{"title|a|b||"},
		},
		"not stored, and the history knows nothing": {
			nil, IssueFields{CreatedAt: tBefore, Title: "b", Priority: "High", Description: "d"}, nil, nil,
		},
		"not stored, with fields that the history names": {
			nil,
			IssueFields{
				CreatedAt: tBefore, Title: "b", Priority: "High",
				Milestone: Milestone{ID: "m", Name: "M1"},
			},
			[]HistoryEntry{
				{CreatedAt: tAfter, PriorityChanged: true},
				{CreatedAt: tAfter, MilestoneChanged: true},
			},
			[]string{"priority||High||" + afterStr, "milestone||M1||" + afterStr},
		},
		"not stored, a link and a relation that the history adds": {
			nil,
			IssueFields{
				CreatedAt: tBefore,
				Attachments: []Attachment{
					{ID: "a", URL: "https://example.invalid/o/r/pull/1", PullRequest: true},
					{ID: "old", URL: "https://example.invalid/o/r/pull/2", PullRequest: true},
				},
			},
			[]HistoryEntry{
				{CreatedAt: tLater, RelationChanges: []RelationChange{
					{Kind: RelationBlocks, Action: RelationRemoved, Identifier: "S-1"},
					{Kind: "other", Action: RelationAdded, Identifier: "S-2"},
				}},
				{CreatedAt: tAfter, AttachmentID: "a", RelationChanges: []RelationChange{
					{Kind: RelationBlocks, Action: RelationAdded, Identifier: "S-1"},
				}},
			},
			[]string{
				"pull request||https://example.invalid/o/r/pull/1||" + afterStr,
				"blocks|S-1|||" + laterStr,
			},
		},
	} {
		got := compared(t, c.was, c.is, c.history)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// TestAddedAgain checks that an issue kept under a project that is added
// again, and has had no poll since, is not compared with that old row: its
// history is needed, and no change is found.
func TestAddedAgain(t *testing.T) {
	kept := []Issue{mustTestIssue(t, IssueFields{ID: "a", Title: "old", Project: Project{ID: "p"}})}
	came := []Issue{mustTestIssue(t, IssueFields{ID: "a", Title: "new", Project: Project{ID: "q", Name: "two"}})}
	from := map[string]time.Time{"q": {}}
	needed := HistoryNeeded(kept, came, from)
	changed := Changes(kept, came, map[string][]HistoryEntry{"a": {}}, from)
	if !slices.Equal(needed, []string{"a"}) || len(changed) != 0 {
		t.Error(needed, changed)
	}
}
