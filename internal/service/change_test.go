package service

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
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

// seen returns a look that writes down the changes of project p, one repository
// o/r and project q, all since from.
func seen(t *testing.T) watched {
	t.Helper()
	since := at(t, from)
	return watched{
		since: map[string]time.Time{"p": since, "q": since, "o/r": since},
		asked: at(t, later),
	}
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
func said(changes []store.Change) []string {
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
// was is "", that Linear answers as is with these entries of history.
func compared(t *testing.T, was, is, history string) []string {
	t.Helper()
	var stored []linear.Issue
	if was != "" {
		stored = append(stored, decode[linear.Issue](t, was))
	}
	diffs := issueDiffs(seen(t),
		[]linear.Issue{decode[linear.Issue](t, is)}, stored)
	var changes []store.Change
	for _, d := range diffs {
		if history != "" {
			d.history = decode[[]linear.Entry](t, history)
		}
		changes = append(changes, d.compare()...)
	}
	return said(changes)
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

// pulls returns the changes of a pull request of o/r, stored as was or not at
// all when was is "", that GitHub answers as is.
func pulls(t *testing.T, was, is string) []string {
	t.Helper()
	whole := func(fields string) github.PullRequest {
		return decode[github.PullRequest](t, `{"number":1,"repository":`+
			`{"nameWithOwner":"O/R"}`+fields+`}`)
	}
	var stored []github.PullRequest
	if was != "" {
		stored = append(stored, whole(was))
	}
	return said(pullRequestChanges(
		seen(t), []github.PullRequest{whole(is)}, stored,
	))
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

// TestFrom checks from when a change counts: the later of the first look and an
// hour before the last answer, and not at all before a first look.
func TestFrom(t *testing.T) {
	look := store.Look{
		Asked:         at(t, later),
		FollowedSince: map[string]time.Time{"p": at(t, from)},
	}
	for name, c := range map[string]struct {
		answered, want string
	}{
		"just after the first look": {after, from},
		"long after":                {"2026-12-27T10:00:00Z", "2026-12-27T09:00:00Z"},
	} {
		w := watching(look, store.Look{Answered: at(t, c.answered)})
		got, ok := w.from("p")
		if _, other := w.from("q"); !ok || other || !got.Equal(at(t, c.want)) {
			t.Error(name, got, ok, other)
		}
	}
}

// TestFollowedSince checks that a first look gives each thing its time, that a
// later one and a failed one keep it, and that one that is removed and added
// again, also while the service gives no answer, gets a first look.
func TestFollowedSince(t *testing.T) {
	var answer got
	l, _, _ := turned(t, time.Now(), func() got { return answer })
	ctx := t.Context()
	turn := func() map[string]time.Time {
		t.Helper()
		state, err := store.ReadState(ctx, l.store)
		if err == nil {
			// A look is due again.
			state.Linear.Asked = time.Time{}
			err = l.store.KeepLook(ctx, store.Linear, state.Linear)
		}
		if err == nil {
			err = l.turn(ctx)
		}
		if err == nil {
			state, err = store.ReadState(ctx, l.store)
		}
		if err != nil {
			t.Fatal(err)
		}
		return state.Linear.FollowedSince
	}
	first := turn()
	if len(first) != 1 || first["p"].IsZero() {
		t.Fatal(first)
	}
	if again := turn(); !again["p"].Equal(first["p"]) {
		t.Error("a second look:", again)
	}
	answer = got{failure: io.ErrUnexpectedEOF}
	if failed := turn(); !failed["p"].Equal(first["p"]) {
		t.Error("a failed look:", failed)
	}
	err := l.store.Unfollow(ctx, "o/r")
	if removed := turn(); err != nil || len(removed) != 0 {
		t.Error("removed:", removed, err)
	}
	err = l.store.Follow(ctx, "o/r", followed.Following)
	if added := turn(); err != nil || len(added) != 0 {
		t.Error("added during an outage:", added, err)
	}
	answer = got{}
	if back := turn(); back["p"].IsZero() || back["p"].Equal(first["p"]) {
		t.Error("answering again:", back)
	}
}

// TestFirstLookAfterUpdate checks that the first look of this zk, after one
// that kept marks and no times, asks for every pull request again, keeps their
// IDs, and notes no change.
func TestFirstLookAfterUpdate(t *testing.T) {
	home := t.TempDir()
	apply(t, home, `insert into pull_requests values ('o/r', 1, '', '`+
		pull("1", "OPEN")+`')`)
	whole := strings.Replace(pull("1", "OPEN"), `{`,
		`{"createdAt":"2099-01-01T00:00:00Z","comments":{"nodes":[`+
			`{"id":"c","createdAt":"2099-01-01T00:00:00Z"}]},`, 1)
	api := &hub{marks: []string{`{"id":"P1"}`}, pulls: []string{whole}}
	f := served(t, home, api, api)
	s := opened(t, home)
	marks, _, err := f.marks(t.Context(), []string{"o/r"}, nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	last := store.Look{
		Answered: time.Now(), Seen: map[string]string{"P1": marks["P1"]},
	}
	answer, err := f.askGitHub(t.Context(), s, followed, last)
	if err == nil && answer.failure == nil {
		err = s.KeepLook(t.Context(), store.GitHub, last, answer.answers...)
	}
	if err != nil || answer.failure != nil {
		t.Fatal(err, answer.failure)
	}
	if !slices.EqualFunc(api.asked, [][]string{{"P1"}}, slices.Equal) {
		t.Error("asked in full for", api.asked)
	}
	ids := column(t, home, `select json_extract(pull_request,
		'$.comments.nodes[0].id') from pull_requests`)
	changes := column(t, home, `select kind from changes`)
	if !slices.Equal(ids, []string{"c"}) || len(changes) != 0 {
		t.Error(ids, changes)
	}
}

// TestBrokenStoredRows checks that a stored row that cannot be read, of an
// issue or a pull request that came, open or not, is a failure of the database.
func TestBrokenStoredRows(t *testing.T) {
	home := t.TempDir()
	apply(t, home,
		`insert into issues values ('a', 'SPA-1', 'p', 'finished', 'no JSON')`,
		`insert into pull_requests values ('o/r', 1, 'merged', 'no JSON')`)
	lin := testutil.NewFakeAPI(200, titled)
	api := &hub{
		marks: []string{`{"id":"P1"}`}, pulls: []string{pull("1", "OPEN")},
	}
	f := served(t, home, lin, api)
	s := opened(t, home)
	if _, err := f.askLinear(t.Context(), s, followed, store.Look{}); err == nil {
		t.Error("read a broken issue")
	}
	if _, err := f.askGitHub(t.Context(), s, followed, store.Look{}); err == nil {
		t.Error("read a broken pull request")
	}
}

// titled is an answer with the stored issue a, renamed.
const titled = `{"data":{"list":{"pageInfo":{},"nodes":[{"id":"a",` +
	`"title":"new","project":{"id":"p","name":"one"}}]}}}`

// silent is the history of that issue, with nothing in it.
const silent = `{"data":{"list":{"pageInfo":{},"nodes":[{"id":"a",` +
	`"history":{"nodes":[]}}]}}}`

// stored makes a home with that issue under its old title, and returns the look
// that follows it.
func stored(t *testing.T) (string, store.Look) {
	t.Helper()
	home := t.TempDir()
	apply(t, home, `insert into issues values ('a', 'SPA-1', 'p', '', `+
		`'{"id":"a","title":"old","project":{"id":"p"}}')`)
	look := followed
	look.Asked = time.Now()
	look.FollowedSince = map[string]time.Time{"p": {}}
	return home, look
}

// TestHistory checks that a change asks for the history, that a look without
// an answer to it keeps nothing, and that a comment asks for none.
func TestHistory(t *testing.T) {
	home, look := stored(t)
	api := testutil.NewFakeAPI(200, titled)
	api.On("history(", 500, "{}")
	f := served(t, home, api, api)
	s := opened(t, home)
	answer, err := f.askLinear(t.Context(), s, look, store.Look{})
	if err != nil || answer.failure == nil || answer.answers != nil ||
		!strings.HasPrefix(answer.failure.Error(),
			"asking Linear for the history of issues: ") {
		t.Error(answer, err)
	}
	api.Take()
	api.Respond(200, `{"data":{"list":{"pageInfo":{},"nodes":[{"id":"a",`+
		`"title":"old","project":{"id":"p"},"comments":{"nodes":[{"id":"c",`+
		`"createdAt":"2099-01-01T00:00:00Z"}]}}]}}}`)
	answer, err = f.askLinear(t.Context(), s, look, store.Look{})
	if err == nil && answer.failure == nil {
		err = s.KeepLook(t.Context(), store.Linear, look, answer.answers...)
	}
	changes := column(t, home, `select kind from changes`)
	if requests := api.Take(); err != nil || len(requests) != 1 ||
		!slices.Equal(changes, []string{"comment"}) {
		t.Error(err, answer.failure, requests, changes)
	}
}

// TestAddedAgain checks that an issue stored under a project that is added
// again, and has had no look since, is not compared with that old row.
func TestAddedAgain(t *testing.T) {
	// Stored under p, which the look follows again, and found in q.
	home, look := stored(t)
	look.Following = append(slices.Clone(look.Following),
		store.Followed{Repository: "o/r", Project: "q", Name: "two"})
	look.FollowedSince = map[string]time.Time{"q": {}}
	api := testutil.NewFakeAPI(200, strings.Replace(titled,
		`{"id":"p","name":"one"}`, `{"id":"q","name":"two"}`, 1))
	api.On("history(", 200, silent)
	f := served(t, home, api, api)
	s := opened(t, home)
	answer, err := f.askLinear(t.Context(), s, look, store.Look{})
	if err == nil && answer.failure == nil {
		err = s.KeepLook(t.Context(), store.Linear, look, answer.answers...)
	}
	changes := column(t, home, `select kind from changes`)
	if err != nil || answer.failure != nil || len(changes) != 0 {
		t.Error(err, answer.failure, changes)
	}
}

// TestStoppedAtHistory checks that a service that stops while the history
// question waits for its answer writes nothing, and that the next one notes the
// change once.
func TestStoppedAtHistory(t *testing.T) {
	home, _ := stored(t)
	apply(t, home, following, `insert into state values ('linear', `+
		`'{"followedSince":{"p":"2026-01-01T00:00:00Z"}}')`)
	asked := make(chan struct{}, 1)
	hang := true
	lin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		switch {
		case err != nil:
			t.Error(err)
		case !strings.Contains(string(body), "history("):
			_, _ = io.WriteString(w, titled)
		case hang:
			asked <- struct{}{}
			<-r.Context().Done()
		default:
			_, _ = io.WriteString(w, silent)
		}
	})
	f := served(t, home, lin, testutil.NewFakeAPI(200, noMarks))
	r := start(t, f)
	<-asked
	err := r.ends()
	if got := column(t, home, `select kind from changes`); err != nil ||
		len(got) != 0 || !slices.Equal(column(t, home,
		`select json_extract(issue, '$.title') from issues`), []string{"old"}) {
		t.Fatal("written:", got, err)
	}
	hang = false
	s := opened(t, home)
	for range 2 {
		began := time.Now().Round(0)
		r = start(t, f)
		// Until this service has written a look of its own.
		for deadline := began.Add(20 * time.Second); ; {
			state, err := store.ReadState(t.Context(), s)
			if err != nil || time.Now().After(deadline) {
				t.Fatal("no look:", err)
			}
			if state.Linear.Service.After(began) {
				break
			}
			<-time.After(10 * time.Millisecond)
		}
		if err := r.ends(); err != nil {
			t.Fatal(err)
		}
	}
	got := column(t, home, `select kind || ' ' || new_value from changes`)
	if !slices.Equal(got, []string{"title new"}) {
		t.Error(got)
	}
}
