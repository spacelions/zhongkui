package changes

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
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
// change on GitHub has nothing that it was before. The long text follows the
// new value.
func said(changes []Change) []string {
	var all []string
	for _, c := range changes {
		when := ""
		if !c.Happened.IsZero() {
			when = c.Happened.UTC().Format(time.RFC3339)
		}
		value := c.New
		if c.New != "" && c.Text != "" {
			value += ": "
		}
		all = append(all, strings.Join(
			[]string{c.Kind, "", value + c.Text, c.Who, when}, "|",
		))
	}
	return all
}

// changedPullRequests returns the changes of a pull request of o/r, kept
// as was or not at all when was is "", that GitHub returns as is. The changes
// of o/r are written down since from.
func changedPullRequests(t *testing.T, was, is string) []string {
	t.Helper()
	whole := func(fields string) response.GitHubPullRequest {
		return decode[response.GitHubPullRequest](t, `{"number":1,`+
			`"repository":{"nameWithOwner":"O/R"}`+fields+`}`)
	}
	var stored []response.GitHubPullRequest
	if was != "" {
		stored = append(stored, whole(was))
	}
	since, err := time.Parse(time.RFC3339, from)
	if err != nil {
		t.Fatal(err)
	}
	return said(Of(stored, []response.GitHubPullRequest{whole(is)},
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
		"a run from before the first poll": {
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
			[]string{"review||COMMENTED: \n one\n\ntwo\nthree||" + from},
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
		got := changedPullRequests(t, c.was, c.is)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// TestKeepMergeable checks that an open pull request that GitHub does not yet
// know to be mergeable keeps what was kept of it, matched by its key whatever
// the case, and that nothing else changes.
func TestKeepMergeable(t *testing.T) {
	pull := func(
		name string, number int, state, mergeable string,
	) response.GitHubPullRequest {
		p := response.GitHubPullRequest{
			Number: number, State: state, Mergeable: mergeable,
		}
		p.Repository.NameWithOwner = name
		return p
	}
	kept := []response.GitHubPullRequest{
		pull("o/r", 1, "OPEN", "CONFLICTING"),
		pull("o/r", 2, "OPEN", "MERGEABLE"),
		pull("o/r", 3, "OPEN", "MERGEABLE"),
		pull("o/r", 4, "OPEN", ""),
	}
	came := []response.GitHubPullRequest{
		pull("O/R", 1, "OPEN", "UNKNOWN"),
		pull("o/r", 2, "OPEN", "CONFLICTING"),
		pull("o/r", 3, "MERGED", "UNKNOWN"),
		pull("o/r", 4, "OPEN", "UNKNOWN"),
		pull("o/r", 5, "OPEN", "UNKNOWN"),
	}
	KeepMergeable(kept, came)
	var got []string
	for _, p := range came {
		got = append(got, p.Mergeable)
	}
	want := []string{
		"CONFLICTING", "CONFLICTING", "UNKNOWN", "UNKNOWN", "UNKNOWN",
	}
	if !slices.Equal(got, want) {
		t.Errorf("mergeable = %q, want %q", got, want)
	}
}
