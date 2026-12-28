package poll

import (
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
)

// The time from which the changes of these tests count, and times about it.
const (
	from  = "2026-12-26T10:00:00Z"
	after = "2026-12-26T10:00:01Z"
	later = "2026-12-26T11:00:00Z"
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

// TestFrom checks from when a change counts: the later of the first poll and an
// hour before the last answer, and not at all before a first poll.
func TestFrom(t *testing.T) {
	poll := store.Poll{
		Asked:         at(t, later),
		FollowedSince: map[string]time.Time{"p": at(t, from)},
	}
	for name, c := range map[string]struct {
		answered, want string
	}{
		"just after the first poll": {after, from},
		"long after":                {"2026-12-27T10:00:00Z", "2026-12-27T09:00:00Z"},
	} {
		w := watching(poll, store.Poll{Answered: at(t, c.answered)})
		got, ok := w.from("p")
		if _, other := w.from("q"); !ok || other || !got.Equal(at(t, c.want)) {
			t.Error(name, got, ok, other)
		}
	}
}

// TestLongText checks that of a long text its first lines are kept in the new
// value, after what else it has, and that the other values are kept whole.
func TestLongText(t *testing.T) {
	home := t.TempDir()
	apply(t, home)
	s := opened(t, home)
	const text = "\n one\n\ntwo\nthree"
	whole := strings.Repeat("a", 201) + "\nb\nc"
	rows := []store.Change{
		{
			Service: store.GitHub, Item: "i", Kind: "review",
			New: "COMMENTED", Text: text,
		},
		{
			Service: store.GitHub, Item: "i", Kind: "review",
			New: "APPROVED", Text: "\n \n",
		},
		{Service: store.GitHub, Item: "i", Kind: "comment", Text: text},
	}
	rows = append(rows, linearRows([]linear.Change{
		{Item: "i", Kind: "title", Old: whole, New: whole},
		{Item: "i", Kind: "comment", Text: text},
	}, time.Time{})...)
	err := s.KeepPoll(t.Context(), store.GitHub, store.Poll{},
		store.ChangeAnswer(rows))
	got := column(t, home, `select old_value || '|' || new_value from changes
		order by id`)
	want := []string{
		"|COMMENTED: one\ntwo", "|APPROVED", "|one\ntwo",
		whole + "|" + whole, "|one\ntwo",
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%q, %v", got, err)
	}
}

// TestFollowedSince checks that a first poll gives each thing its time, that a
// later one and a failed one keep it, and that one that is removed and added
// again, also while the service gives no answer, gets a first poll.
func TestFollowedSince(t *testing.T) {
	var answer got
	l, _, _ := turned(t, time.Now(), func() got { return answer })
	ctx := t.Context()
	turn := func() map[string]time.Time {
		t.Helper()
		state, err := store.ReadState(ctx, l.store)
		if err == nil {
			// A poll is due again.
			state.Linear.Asked = time.Time{}
			err = l.store.KeepPoll(ctx, store.Linear, state.Linear)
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
		t.Error("a second poll:", again)
	}
	answer = got{failure: io.ErrUnexpectedEOF}
	if failed := turn(); !failed["p"].Equal(first["p"]) {
		t.Error("a failed poll:", failed)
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

// TestFirstPollAfterUpdate checks that the first poll of this zk, after one
// that kept marks and no times, asks for every pull request again, keeps their
// IDs, and notes no change.
func TestFirstPollAfterUpdate(t *testing.T) {
	home := t.TempDir()
	apply(t, home, `insert into pull_requests values ('o/r', 1, '', '`+
		pull("1", "OPEN")+`')`)
	whole := strings.Replace(pull("1", "OPEN"), `{`,
		`{"createdAt":"2099-01-01T00:00:00Z","comments":{"nodes":[`+
			`{"id":"c","createdAt":"2099-01-01T00:00:00Z"}]},`, 1)
	api := &hub{marks: []string{`{"id":"P1"}`}, pullRequests: []string{whole}}
	_, gh := served(t, api, api)
	s := opened(t, home)
	marks := polledOnce(t, gh)
	apply(t, home, seenRow(t, map[string]string{"P1": marks["P1"]}))
	api.asked = nil
	last := store.Poll{Answered: time.Now()}
	answer, err := askGitHub(t.Context(), gh, s, followed, last)
	if err == nil && answer.failure == nil {
		err = s.KeepPoll(t.Context(), store.GitHub, last, answer.answers...)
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
	linAPI := testutil.NewFakeAPI(200, titled)
	api := &hub{
		marks: []string{`{"id":"P1"}`}, pullRequests: []string{pull("1", "OPEN")},
	}
	lin, gh := served(t, linAPI, api)
	s := opened(t, home)
	if _, err := askLinear(t.Context(), lin, s, followed, store.Poll{}); err ==
		nil {
		t.Error("read a broken issue")
	}
	if _, err := askGitHub(t.Context(), gh, s, followed, store.Poll{}); err ==
		nil {
		t.Error("read a broken pull request")
	}
}

// titled is an answer with the stored issue a, renamed.
const titled = `{"data":{"list":{"pageInfo":{},"nodes":[{"id":"a",` +
	`"title":"new","project":{"id":"p","name":"one"}}]}}}`

// stored makes a home with that issue under its old title, and returns the poll
// that follows it.
func stored(t *testing.T) (string, store.Poll) {
	t.Helper()
	home := t.TempDir()
	apply(t, home, `insert into issues values ('a', 'SPA-1', 'p', '', `+
		`'{"id":"a","title":"old","project":{"id":"p"}}')`)
	poll := followed
	poll.Asked = time.Now()
	poll.FollowedSince = map[string]time.Time{"p": {}}
	return home, poll
}

// TestHistory checks that a change asks for the history, that a poll without
// an answer to it keeps nothing, and that a comment asks for none.
func TestHistory(t *testing.T) {
	home, poll := stored(t)
	api := testutil.NewFakeAPI(200, titled)
	api.On("history(", 500, "{}")
	lin, _ := served(t, api, api)
	s := opened(t, home)
	answer, err := askLinear(t.Context(), lin, s, poll, store.Poll{})
	if err != nil || answer.failure == nil || answer.answers != nil ||
		!strings.HasPrefix(answer.failure.Error(),
			"asking Linear for the history of issues: ") {
		t.Error(answer, err)
	}
	api.Take()
	api.Respond(200, `{"data":{"list":{"pageInfo":{},"nodes":[{"id":"a",`+
		`"title":"old","project":{"id":"p"},"comments":{"nodes":[{"id":"c",`+
		`"createdAt":"2099-01-01T00:00:00Z"}]}}]}}}`)
	answer, err = askLinear(t.Context(), lin, s, poll, store.Poll{})
	if err == nil && answer.failure == nil {
		err = s.KeepPoll(t.Context(), store.Linear, poll, answer.answers...)
	}
	changes := column(t, home, `select kind from changes`)
	if requests := api.Take(); err != nil || len(requests) != 1 ||
		!slices.Equal(changes, []string{"comment"}) {
		t.Error(err, answer.failure, requests, changes)
	}
}
