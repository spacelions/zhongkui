package linear

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

// The time from which the changes of these tests count, and times about it.
const (
	from   = "2026-12-26T10:00:00Z"
	before = "2026-12-26T09:59:59Z"
	after  = "2026-12-26T10:00:01Z"
	later  = "2026-12-26T11:00:00Z"
)

// at returns the time that text says.
func at(t *testing.T, text string) time.Time {
	t.Helper()
	when, err := time.Parse(time.RFC3339, text)
	if err != nil {
		t.Fatal(err)
	}
	return when
}

// decode returns the value that the JSON text is, with AT, BEFORE and AFTER in
// it standing for those times.
func decode[T any](t *testing.T, text string) T {
	t.Helper()
	text = strings.NewReplacer(
		"AT", from, "BEFORE", before, "AFTER", after, "LATER", later,
	).Replace(text)
	var value T
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		t.Fatal(text, err)
	}
	return value
}

// said returns each change as its kind, what from and to, who and when.
func said(changes []Change) []string {
	var all []string
	for _, c := range changes {
		when := ""
		if !c.Happened.IsZero() {
			when = c.Happened.UTC().Format(time.RFC3339)
		}
		all = append(all, strings.Join(
			[]string{c.Kind, c.Old, c.New, c.Who, when}, "|",
		))
	}
	return all
}

// compared returns the changes of an issue, stored as was or not at all when
// was is "", that Linear answers as is with these entries of history. The
// changes of projects p and q are written down, all since from.
func compared(t *testing.T, was, is, history string) []string {
	t.Helper()
	var stored []Issue
	if was != "" {
		stored = append(stored, decode[Issue](t, was))
	}
	now := decode[Issue](t, is)
	entries := map[string][]Entry{}
	if history != "" {
		entries[now.ID] = decode[[]Entry](t, history)
	}
	since := at(t, from)
	return said(changesOf(stored, []Issue{now}, entries,
		map[string]time.Time{"p": since, "q": since}))
}

// inP is an issue of project p with these fields more.
func inP(fields string) string {
	return `{"id":"i","project":{"id":"p","name":"one"}` + fields + `}`
}

// TestIssueRules checks the rules of the changes in Linear on their own.
func TestIssueRules(t *testing.T) {
	comment := func(created, edited string) string {
		return `,"comments":{"nodes":[{"id":"c","body":"b","createdAt":"` +
			created + `"` + edited + `}]}`
	}
	status := func(name, started string) string {
		return `,"state":{"name":"` + name + `"},"stateHistory":{"nodes":[` +
			`{"startedAt":"` + started + `"}]}`
	}
	entry := `[{"createdAt":"LATER","actor":{"name":"Ada"},` +
		`"toState":{"name":"Done"}}]`
	// Two moves to Todo, the earlier one from before the stored status, Doing,
	// started.
	const earlier = `{"createdAt":"AT","actor":{"name":"Bo"},` +
		`"toState":{"name":"Todo"}}`
	const newest = `{"createdAt":"LATER","actor":{"name":"Ada"},` +
		`"toState":{"name":"Todo"}}`
	for name, c := range map[string]struct {
		was, is, history string
		want             []string
	}{
		"both moves to a status are there": {
			inP(status("Doing", "AFTER")), inP(status("Todo", "LATER")),
			"[" + newest + "," + earlier + "]",
			[]string{"status|Doing|Todo|Ada|" + later},
		},
		"only the earlier move to a status is there": {
			inP(status("Doing", "AFTER")), inP(status("Todo", "LATER")),
			"[" + earlier + "]",
			[]string{"status|Doing|Todo||" + later},
		},
		"a comment just before": {
			inP(""), inP(comment("BEFORE", "")), "", nil,
		},
		"a comment at the time": {
			inP(""), inP(comment("AT", "")), "",
			[]string{"comment||b||" + from},
		},
		"written and edited between two looks": {
			inP(""), inP(comment("AFTER", `,"editedAt":"LATER"`)), "",
			[]string{"comment||b||" + after},
		},
		"an old one edited": {
			inP(comment("BEFORE", "")),
			inP(comment("BEFORE", `,"editedAt":"AFTER"`)), "",
			[]string{"comment edited||b||" + after},
		},
		"an edit that was seen": {
			inP(comment("BEFORE", `,"editedAt":"AFTER"`)),
			inP(comment("BEFORE", `,"editedAt":"AFTER"`)), "", nil,
		},
		"an old one edited before": {
			inP(comment("BEFORE", "")),
			inP(comment("BEFORE", `,"editedAt":"BEFORE"`)), "", nil,
		},
		"a new issue just before": {
			"", inP(`,"createdAt":"BEFORE"`), "", nil,
		},
		"a new issue": {
			"", inP(`,"createdAt":"AT","addedToProjectAt":"AFTER"` +
				status("Todo", "AT")), "",
			[]string{"created||||" + from},
		},
		"moved into the project just before": {
			"", inP(`,"createdAt":"BEFORE","addedToProjectAt":"BEFORE"`), "",
			nil,
		},
		"moved between followed projects": {
			`{"id":"i","project":{"id":"q","name":"two"}}`,
			inP(`,"addedToProjectAt":"AFTER"`), "",
			[]string{"moved|two|one||" + after},
		},
		"stored under a project that is not followed": {
			`{"id":"i","title":"a","project":{"id":"x","name":"x"}}`,
			inP(`,"title":"b"`), "", nil,
		},
		"a status with a later entry": {
			inP(status("Todo", "BEFORE")), inP(status("Done", "AFTER")), entry,
			[]string{"status|Todo|Done|Ada|" + after},
		},
		"a status with a later entry, not stored": {
			"", inP(`,"createdAt":"BEFORE"` + status("Done", "AFTER")), entry,
			[]string{"status||Done|Ada|" + after},
		},
		"a status from before, not stored": {
			"", inP(`,"createdAt":"BEFORE"` + status("Done", "BEFORE")), "",
			nil,
		},
		"a description": {
			inP(`,"description":"a"`), inP(`,"description":"b"`), "",
			[]string{"description||||"},
		},
		"a priority and a milestone": {
			inP(`,"priorityLabel":"Low","projectMilestone":{"id":"m",` +
				`"name":"M1"}`),
			inP(`,"priorityLabel":"High","projectMilestone":{"id":"n",` +
				`"name":"M2"}`), "",
			[]string{"priority|Low|High||", "milestone|M1|M2||"},
		},
		"a link that was removed": {
			inP(`,"attachments":{"nodes":[` +
				`{"url":"https://github.com/o/r/pull/1"}]}`), inP(""), "",
			[]string{"pull request|https://github.com/o/r/pull/1|||"},
		},
		"blocked by another issue": {
			inP(""), inP(`,"inverseRelations":{"nodes":[{"type":"blocks",` +
				`"issue":{"identifier":"S-1"}}]}`), "",
			[]string{"blocked by||S-1||"},
		},
		"no longer blocked by another issue": {
			inP(`,"inverseRelations":{"nodes":[{"type":"blocks",` +
				`"issue":{"identifier":"S-1"}}]}`), inP(""),
			`[{"createdAt":"AFTER","actor":{"name":"Ada"},"relationChanges":` +
				`[{"type":"rb","identifier":"S-1"}]}]`,
			[]string{"blocked by|S-1||Ada|" + after},
		},
		"a renamed status": {
			inP(status("Todo", "BEFORE")), inP(status("To do", "BEFORE")), "",
			nil,
		},
		"a status without a start": {
			inP(`,"state":{"name":"Todo"}`), inP(`,"state":{"name":"Done"}`),
			"",
			[]string{"status|Todo|Done||"},
		},
		"a renamed milestone": {
			inP(`,"projectMilestone":{"id":"m","name":"M1"}`),
			inP(`,"projectMilestone":{"id":"m","name":"M one"}`), "", nil,
		},
		"a milestone that got its ID": {
			inP(`,"projectMilestone":{"name":"M1"}`),
			inP(`,"projectMilestone":{"id":"m","name":"M1"}`), "", nil,
		},
		"links that are no pull requests": {
			inP(""), inP(`,"attachments":{"nodes":[` +
				`{"url":"https://gitlab.com/o/r/pull/1"},` +
				`{"url":"https://github.com/o/r/issues/1"},` +
				`{"url":"https://github.com/o/r/pull/1/files"}]}`), "", nil,
		},
		"a change that the history does not know": {
			inP(`,"title":"a"`), inP(`,"title":"b"`), "",
			[]string{"title|a|b||"},
		},
		"not stored, and the history knows nothing": {
			"", inP(`,"createdAt":"BEFORE","title":"b","priorityLabel":"High",` +
				`"description":"d"`), "", nil,
		},
		"not stored, with fields that the history names": {
			"", inP(`,"createdAt":"BEFORE","title":"b","priorityLabel":"High"` +
				`,"projectMilestone":{"id":"m","name":"M1"}`),
			`[{"createdAt":"AFTER","toPriority":0},` +
				`{"createdAt":"AFTER","fromProjectMilestone":{"id":"n"}}]`,
			[]string{
				"priority||High||" + after, "milestone||M1||" + after,
			},
		},
		"not stored, a link and a relation that the history adds": {
			"", inP(`,"createdAt":"BEFORE","attachments":{"nodes":[` +
				`{"id":"a","url":"https://github.com/o/r/pull/1"},` +
				`{"id":"old","url":"https://github.com/o/r/pull/2"}]}`),
			`[{"createdAt":"LATER","relationChanges":` +
				`[{"type":"rx","identifier":"S-1"},{"type":"ar",` +
				`"identifier":"S-2"}]},` +
				`{"createdAt":"AFTER","attachmentId":"a","relationChanges":` +
				`[{"type":"ax","identifier":"S-1"}]}]`,
			[]string{
				"pull request||https://github.com/o/r/pull/1||" + after,
				"blocks|S-1|||" + later,
			},
		},
	} {
		got := compared(t, c.was, c.is, c.history)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// TestFirstLines checks that what is kept of a long text is its first two lines
// with something in them, cut at 200 characters, not bytes.
func TestFirstLines(t *testing.T) {
	long := strings.Repeat("中", 199)
	for text, want := range map[string]string{
		"":                       "",
		"\n \r\n":                "",
		"one":                    "one",
		"\r\n one \r\n\r\ntwo\n": "one\ntwo",
		"one\ntwo\nthree":        "one\ntwo",
		long + "文字":              long + "文",
	} {
		if got := firstLines(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}
