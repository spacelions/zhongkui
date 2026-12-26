package github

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

// said returns each change as its kind, what from and to, who and when. A
// change on GitHub has nothing that it was before.
func said(changes []Change) []string {
	var all []string
	for _, c := range changes {
		when := ""
		if !c.Happened.IsZero() {
			when = c.Happened.UTC().Format(time.RFC3339)
		}
		all = append(all, strings.Join(
			[]string{c.Kind, "", c.New, c.Who, when}, "|",
		))
	}
	return all
}

// pulls returns the changes of a pull request of o/r, stored as was or not at
// all when was is "", that GitHub answers as is. The changes of o/r are written
// down since from.
func pulls(t *testing.T, was, is string) []string {
	t.Helper()
	whole := func(fields string) PullRequest {
		return decode[PullRequest](t, `{"number":1,"repository":`+
			`{"nameWithOwner":"O/R"}`+fields+`}`)
	}
	var stored []PullRequest
	if was != "" {
		stored = append(stored, whole(was))
	}
	since, err := time.Parse(time.RFC3339, from)
	if err != nil {
		t.Fatal(err)
	}
	return said(changesOf(stored, []PullRequest{whole(is)},
		map[string]Watch{"o/r": {Followed: since, From: since}}))
}

// TestPullRequestRules checks the rules of the changes on GitHub on their own.
func TestPullRequestRules(t *testing.T) {
	const old = `,"createdAt":"BEFORE","state":"OPEN"`
	runs := func(of ...string) string {
		return `,"commits":{"nodes":[{"commit":{"statusCheckRollup":` +
			`{"contexts":{"nodes":[` + strings.Join(of, ",") + `]}}}}]}`
	}
	run := func(result, completed string) string {
		return `{"id":"k","name":"test","status":"COMPLETED","conclusion":"` +
			result + `"` + completed + `}`
	}
	closed := func(when string) string {
		return `,"timelineItems":{"nodes":[{"createdAt":"` + when + `"}]}`
	}
	review := func(state, body, submitted string) string {
		return `,"reviews":{"nodes":[{"id":"r","state":"` + state +
			`","body":"` + body + `","submittedAt":"` + submitted + `"}]}`
	}
	for name, c := range map[string]struct {
		was, is string
		want    []string
	}{
		"opened just before": {"", `,"createdAt":"BEFORE"`, nil},
		"opened": {
			"", `,"createdAt":"AT"`, []string{"opened||||" + from},
		},
		"a row without its opening counts as none": {
			`,"state":"OPEN","headRefOid":"a"`, old + `,"headRefOid":"b"`, nil,
		},
		"a new commit": {
			old + `,"headRefOid":"a"`,
			old + `,"headRefOid":"b","commits":{"nodes":[{"commit":` +
				`{"messageHeadline":"fix"}}]}`,
			[]string{"commit||fix||"},
		},
		"a check after the merge": {
			old, old + `,"mergeCommit":{"statusCheckRollup":{"contexts":` +
				`{"nodes":[` + run("SUCCESS", "") + `]}}}`,
			[]string{"check after merge||test: SUCCESS||"},
		},
		"a comment and a comment on code": {
			old, old + `,"comments":{"nodes":[{"id":"c","body":"hi",` +
				`"createdAt":"AT"}]},"reviews":{"nodes":[{"id":"r",` +
				`"state":"COMMENTED","submittedAt":"AT","comments":` +
				`{"nodes":[{"id":"d","body":"why"}]}}]}`,
			[]string{
				"code comment||why||" + from, "comment||hi||" + from,
			},
		},
		"a run without a time": {
			old, old + runs(run("SUCCESS", "")),
			[]string{"check||test: SUCCESS||"},
		},
		"a run without a time, not stored": {
			"", old + runs(run("SUCCESS", "")), nil,
		},
		"a run from before the first look": {
			old, old + runs(run("SUCCESS", `,"completedAt":"BEFORE"`)), nil,
		},
		"a run with the same result again": {
			old + runs(run("SUCCESS", `,"completedAt":"AFTER"`)),
			old + runs(run("SUCCESS", `,"completedAt":"LATER"`)), nil,
		},
		"a run with another result": {
			old + runs(run("FAILURE", `,"completedAt":"AFTER"`)),
			old + runs(run("SUCCESS", `,"completedAt":"LATER"`)),
			[]string{"check||test: SUCCESS||" + later},
		},
		"a review just before": {
			old, old + review("APPROVED", "", "BEFORE"), nil,
		},
		"a review with a text": {
			old, old + review("COMMENTED", `\n one\n\ntwo\nthree`, "AT"),
			[]string{"review||COMMENTED: one\ntwo||" + from},
		},
		"a comment just before": {
			old, old + `,"comments":{"nodes":[{"id":"c",` +
				`"createdAt":"BEFORE"}]}`, nil,
		},
		"a comment on code whose review came before": {
			old, old + `,"reviews":{"nodes":[{"id":"r","submittedAt":"BEFORE",` +
				`"comments":{"nodes":[{"id":"c","createdAt":"AFTER"}]}}]}`, nil,
		},
		"a conflict, known before": {
			old + `,"mergeable":"MERGEABLE"`, old + `,"mergeable":"CONFLICTING"`,
			[]string{"conflict||||"},
		},
		"a conflict that was there": {
			old + `,"mergeable":"CONFLICTING"`,
			old + `,"mergeable":"CONFLICTING"`, nil,
		},
		"a conflict of one that was never known": {
			old + `,"mergeable":"UNKNOWN"`, old + `,"mergeable":"CONFLICTING"`,
			nil,
		},
		"a conflict of one opened since": {
			"", `,"state":"OPEN","createdAt":"AFTER","mergeable":"CONFLICTING"`,
			[]string{"opened||||" + after, "conflict||||"},
		},
		"closed": {
			old, `,"createdAt":"BEFORE","state":"CLOSED"` + closed("AFTER"),
			[]string{"closed||||" + after},
		},
		"merged, with no event": {
			old, `,"createdAt":"BEFORE","state":"MERGED"`,
			[]string{"merged||||"},
		},
		"closed just before, not stored": {
			"", `,"createdAt":"BEFORE","state":"CLOSED"` + closed("BEFORE"), nil,
		},
		"closed and opened again, not stored": {
			"", old + closed("AFTER"), nil,
		},
		"gone": {old, `,"createdAt":"BEFORE","state":"GONE"`, nil},
	} {
		got := pulls(t, c.was, c.is)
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
