package service

import (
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

// TestLongText checks that of a long text its first lines are kept in the new
// value, after what else it has, and that the other values are kept whole.
func TestLongText(t *testing.T) {
	home := t.TempDir()
	apply(t, home)
	s := opened(t, home)
	const text = "\n one\n\ntwo\nthree"
	whole := strings.Repeat("a", 201) + "\nb\nc"
	rows := githubRows([]github.Change{
		{Item: "i", Kind: "review", New: "COMMENTED", Text: text},
		{Item: "i", Kind: "review", New: "APPROVED", Text: "\n \n"},
		{Item: "i", Kind: "comment", Text: text},
	}, time.Time{})
	rows = append(rows, linearRows([]linear.Change{
		{Item: "i", Kind: "title", Old: whole, New: whole},
		{Item: "i", Kind: "comment", Text: text},
	}, time.Time{})...)
	err := s.KeepLook(t.Context(), store.GitHub, store.Look{},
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
	marks, err := f.github.PullRequestMarks(t.Context(), "o/r", time.Time{})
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
