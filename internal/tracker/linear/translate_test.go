package linear

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/tracker"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/response"
)

func TestTranslateIssue(t *testing.T) {
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	added := created.Add(time.Hour)
	archived := added.Add(time.Hour)

	raw := response.LinearIssue{
		ID: "i1", Identifier: "SPA-1", Title: "Title",
		ArchivedAt:       archived.Format(time.RFC3339),
		CreatedAt:        created,
		AddedToProjectAt: added,
	}
	raw.State.Name, raw.State.Type = "Done", "completed"
	raw.Relations.Nodes = []response.LinearRelation{
		{Type: "blocks", RelatedIssue: response.LinearIdentified{Identifier: "SPA-2"}},
		{Type: "related", RelatedIssue: response.LinearIdentified{Identifier: "SPA-3"}},
	}
	raw.InverseRelations.Nodes = []response.LinearRelation{
		{Type: "blocks", Issue: response.LinearIdentified{Identifier: "SPA-4"}},
		{Type: "duplicate", Issue: response.LinearIdentified{Identifier: "SPA-5"}},
	}
	raw.Attachments.Nodes = []response.LinearAttachment{
		{ID: "a1", URL: "https://github.com/o/r/pull/12"},
		{ID: "a2", URL: "https://github.com/o/r/pull/12/files"},
		{ID: "a3", URL: "https://gitlab.com/o/r/pull/12"},
		{ID: "a4", URL: "https://github.com/o/r/issues/12"},
	}
	raw.Comments.Nodes = []response.LinearComment{
		{ID: "c1", User: response.LinearNamed{Name: "Ada"}, SourceActor: &response.LinearNamed{Name: "mcp"}},
		{ID: "c2", BotActor: response.LinearNamed{Name: "bot"}, Parent: &response.LinearCommentParent{ID: "c1"}},
		{ID: "c3", ExternalUser: response.LinearNamed{Name: "guest"}},
		{ID: "c4"},
	}
	got, err := translateIssue(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !got.State().Finished || got.Closed() != tracker.ClosedFinished ||
		!got.ArchivedAt().Equal(archived) || !got.AddedToProjectAt().Equal(added) {
		t.Errorf("state/times = %+v, archived=%v, added=%v", got.State(), got.ArchivedAt(), got.AddedToProjectAt())
	}
	if got.Links()[0].Blocks != true || got.Links()[1].Blocks != false ||
		got.LinkedFrom()[0].Blocks != true || got.LinkedFrom()[1].Blocks != false {
		t.Errorf("links = %+v, linkedFrom = %+v", got.Links(), got.LinkedFrom())
	}
	wantPR := []bool{true, false, false, false}
	var gotPR []bool
	for _, a := range got.Attachments() {
		gotPR = append(gotPR, a.PullRequest)
	}
	if !slices.Equal(gotPR, wantPR) {
		t.Errorf("PullRequest flags = %v, want %v", gotPR, wantPR)
	}
	comments := got.Comments()
	if comments[0].Author != "Ada" || !comments[0].ThroughProgram ||
		comments[1].Author != "bot" || comments[1].Parent != "c1" || comments[1].ThroughProgram ||
		comments[2].Author != "guest" || comments[3].Author != "" {
		t.Errorf("comments = %+v", comments)
	}

	// Extreme RFC3339 offset (+24:00) normalizes to UTC so JSON marshaling succeeds.
	offset, err := translateIssue(response.LinearIssue{ID: "off", ArchivedAt: "2026-01-02T00:00:00+24:00"})
	if err != nil {
		t.Fatalf("unexpected error for +24:00 offset: %v", err)
	}
	if offset.ArchivedAt().Location() != time.UTC {
		t.Errorf("archivedAt location = %v, want UTC", offset.ArchivedAt().Location())
	}
	if _, err := json.Marshal(offset.ArchivedAt()); err != nil {
		t.Errorf("json.Marshal(archivedAt) failed: %v", err)
	}
	// Invalid archivedAt fails closed.
	bad := response.LinearIssue{ID: "bad", ArchivedAt: "not-a-timestamp"}
	if _, err := translateIssue(bad); err == nil || !strings.Contains(err.Error(), "archivedAt") {
		t.Errorf("invalid archivedAt err = %v", err)
	}
	// Empty ID fails closed through NewIssue.
	if _, err := translateIssues([]response.LinearIssue{{}}); err == nil {
		t.Error("expected error for empty ID")
	}
}

func TestTranslateFinishedStatesAndHistory(t *testing.T) {
	for stateType, want := range map[string]bool{
		"completed": true,
		"canceled":  true,
		"duplicate": true,
		"started":   false,
		"unstarted": false,
		"":          false,
	} {
		raw := response.LinearIssue{ID: "i"}
		raw.State.Type = stateType
		got, err := translateIssue(raw)
		if err != nil || got.State().Finished != want {
			t.Errorf("stateType=%q: finished=%v err=%v", stateType, got.State().Finished, err)
		}
	}

	zero := float64(0)
	entries := map[string][]response.LinearHistoryEntry{
		"i1": {{
			Actor:                response.LinearNamed{Name: ""},
			BotActor:             response.LinearNamed{Name: "bot"},
			SourceActor:          &response.LinearNamed{Name: "api"},
			ToTitle:              "New",
			UpdatedDescription:   true,
			ToPriority:           &zero,
			FromProjectMilestone: &response.LinearMilestone{ID: "m1"},
			ToState:              response.LinearNamed{Name: "Done"},
			AttachmentID:         "a1",
			RelationChanges: []struct {
				Type       string `json:"type"`
				Identifier string `json:"identifier"`
			}{
				{Type: "ax", Identifier: "S-1"},
				{Type: "rx", Identifier: "S-2"},
				{Type: "ab", Identifier: "S-3"},
				{Type: "rb", Identifier: "S-4"},
				{Type: "unknown", Identifier: "S-5"},
			},
		}, {}},
	}
	if translateHistory(nil) != nil {
		t.Error("expected nil for empty history")
	}
	got := translateHistory(entries)["i1"]
	wantRels := []tracker.RelationChange{
		{Kind: tracker.RelationBlocks, Action: tracker.RelationAdded, Identifier: "S-1"},
		{Kind: tracker.RelationBlocks, Action: tracker.RelationRemoved, Identifier: "S-2"},
		{Kind: tracker.RelationBlockedBy, Action: tracker.RelationAdded, Identifier: "S-3"},
		{Kind: tracker.RelationBlockedBy, Action: tracker.RelationRemoved, Identifier: "S-4"},
	}
	if len(got) != 2 || got[0].Actor != "bot" || !got[0].ThroughProgram ||
		!got[0].PriorityChanged || !got[0].MilestoneChanged ||
		!slices.Equal(got[0].RelationChanges, wantRels) ||
		got[1].PriorityChanged || got[1].MilestoneChanged || got[1].ThroughProgram {
		t.Errorf("translated history = %+v", got)
	}
}

// TestAuthor checks that a comment's author is its user, else its bot, else
// the external user who wrote it, and "" when Linear names nobody.
func TestAuthor(t *testing.T) {
	for want, c := range map[string]response.LinearComment{
		"Ada": {
			User:         response.LinearNamed{Name: "Ada"},
			BotActor:     response.LinearNamed{Name: "bot"},
			ExternalUser: response.LinearNamed{Name: "Eve"},
		},
		"bot": {
			BotActor:     response.LinearNamed{Name: "bot"},
			ExternalUser: response.LinearNamed{Name: "Eve"},
		},
		"Eve": {ExternalUser: response.LinearNamed{Name: "Eve"}},
		"":    {},
	} {
		if author := translateComment(c).Author; author != want {
			t.Errorf("got %q, want %q", author, want)
		}
	}
}
