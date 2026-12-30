package linear

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/sharedkernel"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
	"github.com/spacelions/zhongkui/internal/tracker"
)

// list is a response with a page of nodes, and what follows the list.
func list(nodes, pageInfo string) string {
	return `{"data":{"list":{"pageInfo":` + pageInfo +
		`,"nodes":[` + nodes + `]}}}`
}

// last is the page info of a list that does not go on.
const last = `{"hasNextPage":false}`

// TestUserQuery checks that Of sends the key it is handed and returns whose
// it is, and that a refused key gives ErrRefused.
func TestUserQuery(t *testing.T) {
	api := testutil.NewFakeAPI(200, `{"data":{"viewer":{"name":"Ada"}}}`)
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	query := NewUserQuery(server.URL)
	user, err := query.Of(t.Context(), "a-key")
	requests := api.Take()
	if err != nil || user != (tracker.User{Name: "Ada"}) || len(requests) != 1 ||
		requests[0].Header.Get("Authorization") != "a-key" {
		t.Errorf("Of = %v, %v, requests %v", user, err, requests)
	}
	api.Respond(401, "{}")
	if _, err := query.Of(t.Context(), "a-key"); !errors.Is(
		err, tracker.ErrRefused,
	) {
		t.Errorf("Of a refused key: %v, want ErrRefused", err)
	}
}

// TestProjectsQuery checks that All and Linking each get the key afresh with
// the function they were made with, send it, ask about the repository they
// are given, and return Linear's projects.
func TestProjectsQuery(t *testing.T) {
	api := testutil.NewFakeAPI(200, "{}")
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	gets := 0
	query := NewProjectsQuery(server.URL,
		func(context.Context) (string, error) {
			gets++
			return "key-" + strconv.Itoa(gets), nil
		})
	api.RespondOnce(200, list(`{"id":"p","name":"n"}`, last))
	all, err := query.All(t.Context())
	if err != nil || len(all) != 1 || all[0] != (tracker.Project{ID: "p", Name: "n"}) {
		t.Errorf("All = %v, %v", all, err)
	}
	api.RespondOnce(200, list(
		`{"issue":{"id":"a","project":{"id":"p","name":"n"}}}`, last,
	))
	repo, err := sharedkernel.ParseRepository("o/r")
	if err != nil {
		t.Fatal(err)
	}
	linking, err := query.Linking(t.Context(), repo)
	if err != nil || len(linking) != 1 ||
		linking["a"] != (tracker.Project{ID: "p", Name: "n"}) {
		t.Errorf("Linking = %v, %v", linking, err)
	}
	requests := api.Take()
	if gets != 2 || len(requests) != 2 {
		t.Fatalf("%d keys got for requests %v", gets, requests)
	}
	for i, r := range requests {
		if want := "key-" + strconv.Itoa(i+1); r.Header.Get("Authorization") !=
			want {
			t.Errorf("request %d without %s: %v", i, want, r)
		}
	}
	if !strings.Contains(requests[1].String(), "//github.com/o/r/pull/") {
		t.Errorf("Linking asked about another repository: %v", requests[1])
	}
}

// TestProjectsQueryWithoutKey checks that the key function's error is
// returned as it is and nothing is sent.
func TestProjectsQueryWithoutKey(t *testing.T) {
	api := testutil.NewFakeAPI(200, "{}")
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	none := errors.New("no Linear key")
	query := NewProjectsQuery(server.URL,
		func(context.Context) (string, error) { return "", none })
	repo, err := sharedkernel.ParseRepository("o/r")
	if err != nil {
		t.Fatal(err)
	}
	_, allErr := query.All(t.Context())
	_, linkingErr := query.Linking(t.Context(), repo)
	if !errors.Is(allErr, none) || !errors.Is(linkingErr, none) {
		t.Errorf("All: %v, Linking: %v", allErr, linkingErr)
	}
	if requests := api.Take(); len(requests) != 0 {
		t.Errorf("requests without a key: %v", requests)
	}
}

// TestProjectsQueryInvalidRepository checks that zero and non-2-segment
// repositories fail closed before reading the key or calling Linear.
func TestProjectsQueryInvalidRepository(t *testing.T) {
	api := testutil.NewFakeAPI(200, "{}")
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	keyCalls := 0
	query := NewProjectsQuery(server.URL,
		func(context.Context) (string, error) {
			keyCalls++
			return "a-key", nil
		})
	threeSeg, err := sharedkernel.ParseRepository("a/b/c")
	if err != nil {
		t.Fatal(err)
	}
	for name, repo := range map[string]sharedkernel.Repository{
		"zero":           {},
		"three segments": threeSeg,
	} {
		_, err := query.Linking(t.Context(), repo)
		if err == nil || !strings.Contains(err.Error(), "invalid repository") {
			t.Errorf("%s: got %v, want invalid repository error", name, err)
		}
	}
	if keyCalls != 0 || len(api.Take()) != 0 {
		t.Errorf("keyCalls=%d requests=%d, want 0", keyCalls, len(api.Take()))
	}
}

// opened returns a store in a home of its own, that keeps these rows of the
// table issues, each as id, identifier, project, closed and the kept text,
// and the home.
func opened(t *testing.T, rows ...[5]string) (store.Store, string) {
	t.Helper()
	home := t.TempDir()
	s := store.New(home)
	if err := s.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	db := database(t, home)
	for _, r := range rows {
		_, err := db.ExecContext(t.Context(),
			"insert into issues values (?, ?, ?, ?, ?)",
			r[0], r[1], r[2], r[3], r[4])
		if err != nil {
			t.Fatal(err)
		}
	}
	return s, home
}

// database returns the database in home, past the store, closed when the
// test ends.
func database(t *testing.T, home string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(home, "Library",
		"Application Support", "zk", "zk.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// served returns a PollCommand that asks api with the key "a-key", and
// reads what s keeps.
func served(t *testing.T, api *testutil.FakeAPI, s store.Store) PollCommand {
	t.Helper()
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	return NewPollCommand(server.URL, func(context.Context) (string, error) {
		return "a-key", nil
	}, s)
}

// polled runs command with poll, which keeps what it brought.
func polled(t *testing.T, command PollCommand, poll tracker.Poll) {
	t.Helper()
	failure, err := command.Run(t.Context(), poll)
	if err != nil || failure != nil {
		t.Fatal(err, failure)
	}
}

// column returns the one column of what query selects from the database in
// home.
func column(t *testing.T, home, query string) []string {
	t.Helper()
	rows, err := database(t, home).QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			t.Fatal(err)
		}
		all = append(all, value)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return all
}

// following is the poll of these tests: project p, followed and counted.
var following = tracker.Poll{Projects: []string{"p"}}

// TestPollCommand checks what a poll brings: changes since the time it is
// given, and by ID the kept open issues that are no longer listed, one that
// Linear does not return counting as deleted, all asked with the key.
func TestPollCommand(t *testing.T) {
	s, home := opened(t,
		[5]string{"a", "SPA-1", "p", "", `{"id":"a"}`},
		[5]string{
			"b", "SPA-2", "p", "",
			`{"id":"b","identifier":"SPA-2","project":{"id":"p"}}`,
		},
		[5]string{"c", "SPA-3", "p", "", `{"id":"c"}`})
	api := testutil.NewFakeAPI(500, "{}")
	api.RespondOnce(200, list(`{"id":"c","identifier":"SPA-3",`+
		`"project":{"id":"p","name":"one"}}`, last))
	api.RespondOnce(200, list(`{"id":"a","identifier":"SPA-1",`+
		`"project":{"id":"p"},"state":{"type":"completed"}}`, last))
	poll := following
	poll.ChangedSince = time.Date(2026, 1, 2, 2, 4, 5, 0, time.UTC)
	polled(t, served(t, api, s), poll)
	requests := api.Take()
	if len(requests) != 2 ||
		!strings.Contains(requests[0].String(), "2026-01-02T02:04:05Z") ||
		requests[0].Header.Get("Authorization") != "a-key" ||
		!strings.Contains(requests[1].String(), `"archived": true`) {
		t.Error("requests:", requests)
	}
	closed := column(t, home, `select id || ' ' || closed from issues
		where closed <> '' order by id`)
	if want := []string{"a finished", "b archived or deleted"}; !slices.Equal(
		closed, want,
	) {
		t.Error(closed)
	}
}

// TestPollCommandFails checks that without a key, or a response to either
// question, a poll has its reason and nothing to keep.
func TestPollCommandFails(t *testing.T) {
	s, home := opened(t, [5]string{"a", "SPA-1", "p", "", `{"id":"a"}`})
	api := testutil.NewFakeAPI(500, "{}")
	command := served(t, api, s)
	for _, first := range []string{"", list("", last)} {
		if first != "" {
			api.RespondOnce(200, first)
		}
		failure, err := command.Run(t.Context(), following)
		if err != nil || failure == nil ||
			!strings.Contains(failure.Reason, "500") {
			t.Error(failure, err)
		}
	}
	// A response that is not whole keeps nothing, not even its good issue,
	// and is no failure of the database.
	api.RespondOnce(200, list(`{"id":"b"},null`, last))
	failure, err := command.Run(t.Context(), following)
	if err != nil || failure == nil ||
		!strings.Contains(failure.Reason, "without an ID") {
		t.Error(failure, err)
	}
	api.Take()
	none := errors.New("no Linear key")
	command.key = func(context.Context) (string, error) { return "", none }
	failure, err = command.Run(t.Context(), following)
	if err != nil || failure == nil || failure.Reason != none.Error() {
		t.Error(failure, err)
	}
	if requests := api.Take(); len(requests) != 0 {
		t.Error("asked without a key:", requests)
	}
	if ids := column(t, home, `select id from issues`); !slices.Equal(
		ids, []string{"a"},
	) {
		t.Error("kept without a response:", ids)
	}
}

// titled is a response with the kept issue a, renamed.
var titled = list(`{"id":"a","title":"new","project":{"id":"p",`+
	`"name":"one"}}`, last)

// TestPollCommandHistory checks that a change asks for the history, that a
// poll without a response to it keeps nothing, and that a comment asks for
// none.
func TestPollCommandHistory(t *testing.T) {
	s, home := opened(t, [5]string{
		"a", "SPA-1", "p", "",
		`{"id":"a","title":"old","project":{"id":"p"}}`,
	})
	poll := following
	poll.From, poll.Asked = map[string]time.Time{"p": {}}, time.Now()
	api := testutil.NewFakeAPI(200, titled)
	api.On("history(", 500, "{}")
	command := served(t, api, s)
	failure, err := command.Run(t.Context(), poll)
	if err != nil || failure == nil ||
		!strings.HasPrefix(failure.Reason,
			"asking Linear for the history of issues: ") ||
		len(column(t, home, `select kind from changes`)) != 0 {
		t.Error(failure, err)
	}
	api.Take()
	api.Respond(200, list(`{"id":"a","title":"old","project":{"id":"p"},`+
		`"comments":{"nodes":[{"id":"c","createdAt":"2099-01-01T00:00:00Z"}]}}`,
		last))
	polled(t, command, poll)
	changes := column(t, home, `select kind from changes`)
	if requests := api.Take(); len(requests) != 1 ||
		!slices.Equal(changes, []string{"comment"}) {
		t.Error(requests, changes)
	}
}

// TestPollCommandBrokenRows checks that a kept row that cannot be read, of an
// open issue or of one that came, open or not, is a failure of the database.
func TestPollCommandBrokenRows(t *testing.T) {
	for name, row := range map[string][5]string{
		"open": {"b", "SPA-2", "p", "", "no JSON"},
		"came": {"a", "SPA-1", "p", "finished", "no JSON"},
	} {
		s, _ := opened(t, row)
		command := served(t, testutil.NewFakeAPI(200, titled), s)
		failure, err := command.Run(t.Context(), following)
		if err == nil || failure != nil {
			t.Error(name, "read a broken issue:", failure, err)
		}
	}
}

const keptBefore = `{"id":"I1","identifier":"SPA-7","title":"Title",` +
	`"url":"https:/` +
	`/linear.app/i/SPA-7","description":"Description","priorityLabe` +
	`l":"High","archivedAt":"","state":{"name":"In Progress","type"` +
	`:"started"},"project":{"id":"p","name":"one"},"projectMileston` +
	`e":{"name":"M3","id":"m"},"stateHistory":{"nodes":[{"startedAt` +
	`":"2026-01-02T00:00:00Z","endedAt":"2026-01-03T00:00:00Z","sta` +
	`te":{"name":"Todo","type":"unstarted"}}],"pageInfo":{"hasPrevi` +
	`ousPage":true}},"relations":{"pageInfo":{"hasNextPage":true,"e` +
	`ndCursor":""},"nodes":[{"type":"blocks","issue":{"identifier":` +
	`""},"relatedIssue":{"identifier":"SPA-8"}}]},"inverseRelations` +
	`":{"pageInfo":{"hasNextPage":true,"endCursor":""},"nodes":[{"t` +
	`ype":"related","issue":{"identifier":"SPA-6"},"relatedIssue":{` +
	`"identifier":""}}]},"attachments":{"pageInfo":{"hasNextPage":t` +
	`rue,"endCursor":""},"nodes":[{"url":"https://github.com/o/r/pu` +
	`ll/1","id":"a"}]},"comments":{"pageInfo":{"hasNextPage":true,"` +
	`endCursor":"c"},"nodes":[{"body":"Root","createdAt":"2026-01-0` +
	`4T00:00:00Z","user":{"name":"Bob"},"botActor":{"name":""},"ext` +
	`ernalUser":{"name":""},"id":"c1","url":"https://c/1","editedAt` +
	`":"2026-01-05T00:00:00Z","sourceActor":null},{"body":"Reply","` +
	`createdAt":"2026-01-06T00:00:00Z","user":{"name":""},"botActor` +
	`":{"name":"bot"},"externalUser":{"name":""},"id":"c2","url":"h` +
	`ttps://c/2","editedAt":"0001-01-01T00:00:00Z","sourceActor":{"` +
	`name":"api"},"parent":{"id":"c1"}}]},"createdAt":"2026-01-01T0` +
	`0:00:00Z","addedToProjectAt":"2026-01-01T00:00:00Z","creator":` +
	`{"name":"Ada"}}`

// TestIssuesQuery checks that an issue kept by the code from before the front
// door is read back by each read in zk's words with nothing lost.
func TestIssuesQuery(t *testing.T) {
	s, _ := opened(t, [5]string{"I1", "SPA-7", "p", "", keptBefore})
	query := NewIssuesQuery(s)
	open, err := query.Open(t.Context(), []string{"p"})
	all, allErr := query.All(t.Context(), []string{"p"})
	if err = errors.Join(err, allErr); err != nil || len(open) != 1 {
		t.Fatal(open, err)
	}
	filled(t, "Issue", reflect.ValueOf(open[0]))
	if !reflect.DeepEqual(open[0], wantIssue()) || !reflect.DeepEqual(all, open) {
		t.Errorf("got\n%+v\nwant\n%+v", open[0], wantIssue())
	}
	if since := open[0].Since(); !since.Equal(day(2)) {
		t.Error("since:", since)
	}
}

// cutText is a kept issue whose lists Linear cut short as goesOn says, in
// the order state history, relations, inverse relations, attachments and
// comments.
func cutText(goesOn [5]bool) string {
	return fmt.Sprintf(`{"id":"I1","identifier":"SPA-1",`+
		`"stateHistory":{"pageInfo":{"hasPreviousPage":%t}},`+
		`"relations":{"pageInfo":{"hasNextPage":%t}},`+
		`"inverseRelations":{"pageInfo":{"hasNextPage":%t}},`+
		`"attachments":{"pageInfo":{"hasNextPage":%t}},`+
		`"comments":{"pageInfo":{"hasNextPage":%t}}}`,
		goesOn[0], goesOn[1], goesOn[2], goesOn[3], goesOn[4])
}

// TestIssuesQueryCutShort checks that an issue names exactly the one list
// that Linear cut short, each in turn, as one of zk's, and none when Linear
// cut none.
func TestIssuesQueryCutShort(t *testing.T) {
	names := []tracker.List{
		tracker.ListHistory, tracker.ListLinks, tracker.ListLinkedFrom,
		tracker.ListAttachments, tracker.ListComments,
	}
	for i := -1; i < len(names); i++ {
		var goesOn [5]bool
		var want []tracker.List
		if i >= 0 {
			goesOn[i], want = true, []tracker.List{names[i]}
		}
		s, _ := opened(t, [5]string{"I1", "SPA-1", "p", "", cutText(goesOn)})
		issues, err := NewIssuesQuery(s).All(t.Context(), []string{"p"})
		if err != nil || len(issues) != 1 ||
			!slices.Equal(issues[0].CutShort, want) {
			t.Errorf("%v: got %v, %v; want %v", goesOn, issues, err, want)
		}
	}
}

// TestIssuesQueryBroken checks that a kept issue that does not decode fails
// each read, and that a read of no project does not ask the database.
func TestIssuesQueryBroken(t *testing.T) {
	s, _ := opened(t, [5]string{"b", "SPA-2", "p", "", "no JSON"})
	query := NewIssuesQuery(s)
	_, openErr := query.Open(t.Context(), []string{"p"})
	_, allErr := query.All(t.Context(), []string{"p"})
	if openErr == nil || allErr == nil {
		t.Error("no error:", openErr, allErr)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	open, openErr := query.Open(t.Context(), nil)
	all, allErr := query.All(t.Context(), nil)
	if open != nil || all != nil || openErr != nil || allErr != nil {
		t.Error("a read of no project:", open, all, openErr, allErr)
	}
}

// day returns midnight of that day of January 2026, in UTC.
func day(d int) time.Time {
	return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC)
}

// wantIssue is the kept issue in zk's words.
func wantIssue() tracker.Issue {
	return tracker.Issue{
		Identifier: "SPA-7", Title: "Title", URL: "https://linear.app/i/SPA-7",
		Description: "Description", Priority: "High",
		State:   tracker.State{Name: "In Progress", TypeText: "started"},
		Project: tracker.Project{ID: "p", Name: "one"}, Milestone: "M3",
		Creator: "Ada", CreatedAt: day(1),
		History: []tracker.StateChange{{
			StartedAt: day(2), EndedAt: day(3),
			State: tracker.State{Name: "Todo", TypeText: "unstarted"},
		}},
		Links:      []tracker.Link{{Text: "blocks", Identifier: "SPA-8"}},
		LinkedFrom: []tracker.Link{{Text: "related", Identifier: "SPA-6"}},
		Attachments: []tracker.Attachment{
			{ID: "a", URL: "https://github.com/o/r/pull/1"},
		},
		Comments: []tracker.Comment{{
			ID: "c1", Author: "Bob", Body: "Root", URL: "https://c/1",
			CreatedAt: day(4), EditedAt: day(5),
		}, {
			ID: "c2", Parent: "c1", Author: "bot", Body: "Reply",
			URL: "https://c/2", CreatedAt: day(6),
		}},
		CutShort: []tracker.List{
			"state history", "relations", "inverse relations", "attachments",
			"comments",
		},
	}
}

// filled fails for each field of vs that is zero in all of them, going
// into every element of each list, so that a field that zk's words gain is
// read too.
func filled(t *testing.T, path string, vs ...reflect.Value) {
	t.Helper()
	var flat []reflect.Value
	for _, v := range vs {
		if v.Kind() == reflect.Slice {
			for i := range v.Len() {
				flat = append(flat, v.Index(i))
			}
		} else {
			flat = append(flat, v)
		}
	}
	if !slices.ContainsFunc(flat, func(v reflect.Value) bool {
		return !v.IsZero()
	}) {
		t.Errorf("%s is not read", path)
		return
	}
	if flat[0].Kind() != reflect.Struct ||
		flat[0].Type() == reflect.TypeFor[time.Time]() {
		return
	}
	for i := range flat[0].NumField() {
		fields := make([]reflect.Value, 0, len(flat))
		for _, v := range flat {
			fields = append(fields, v.Field(i))
		}
		filled(t, path+"."+flat[0].Type().Field(i).Name, fields...)
	}
}

// TestPollFailure checks that a poll that got no response tells, in zk's
// words, when Linear said to ask again, whether to back off, and a redirect,
// and that a refused key, a refusal to read and a missing key do neither.
func TestPollFailure(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		// wait is Linear's Retry-After, and reason a part of the failure's.
		wait, reason        string
		backOff, redirected bool
	}{
		"limited":       {status: 429, reason: "429", backOff: true},
		"broken":        {status: 502, reason: "502", backOff: true},
		"forbidden":     {status: 403, reason: "403"},
		"refused key":   {status: 401, reason: "the key was refused by Linear"},
		"asked to wait": {status: 429, wait: "90", reason: "429", backOff: true},
		"redirected":    {status: 301, reason: "redirect", redirected: true},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := opened(t)
			api := testutil.NewFakeAPI(c.status, `{}`)
			if c.redirected {
				api.Redirect(c.status, "https://example.com/graphql", `{}`)
			}
			api.Header("Retry-After", c.wait)
			before := time.Now()
			failure, err := served(t, api, s).Run(t.Context(), following)
			if err != nil || failure == nil ||
				!strings.Contains(failure.Reason, c.reason) ||
				failure.BackOff != c.backOff ||
				failure.Redirected != c.redirected ||
				failure.Until.IsZero() != (c.wait == "") {
				t.Fatal(failure, err)
			}
			if c.wait != "" && (failure.Until.Before(before.Add(90*time.Second)) ||
				failure.Until.After(time.Now().Add(90*time.Second))) {
				t.Error("asked to wait until", failure.Until)
			}
		})
	}
	s, _ := opened(t)
	command := served(t, testutil.NewFakeAPI(200, list("", last)), s)
	command.key = func(context.Context) (string, error) {
		return "", errors.New("no Linear key")
	}
	failure, err := command.Run(t.Context(), following)
	if err != nil || failure == nil ||
		*failure != (tracker.Failure{Reason: "no Linear key"}) {
		t.Error("without a key:", failure, err)
	}
}

// TestPollCommandWriteRefused checks that a refused write to the issues table
// returns a database error, no Failure, and leaves the kept row unchanged.
func TestPollCommandWriteRefused(t *testing.T) {
	s, home := opened(t, [5]string{"a", "SPA-1", "p", "", `{"id":"a"}`})
	db := database(t, home)
	if _, err := db.ExecContext(t.Context(),
		`create trigger refuse_issues before insert on issues `+
			`begin select raise(abort, 'no'); end`); err != nil {
		t.Fatal(err)
	}
	failure, err := served(t, testutil.NewFakeAPI(200, titled), s).
		Run(t.Context(), following)
	if err == nil || failure != nil {
		t.Fatalf("Run = (%v, %v), want (nil, error)", failure, err)
	}
	got := column(t, home, `select issue from issues where id = 'a'`)
	if !slices.Equal(got, []string{`{"id":"a"}`}) {
		t.Errorf("kept row changed: %v", got)
	}
}

// TestIssuesQueryAllIncludesClosed checks that All returns closed issues while
// Open excludes them.
func TestIssuesQueryAllIncludesClosed(t *testing.T) {
	s, _ := opened(t,
		[5]string{
			"a", "SPA-1", "p", "",
			`{"id":"a","identifier":"SPA-1","project":{"id":"p"}}`,
		},
		[5]string{
			"b", "SPA-2", "p", "finished",
			`{"id":"b","identifier":"SPA-2","state":{"type":"completed"},` +
				`"project":{"id":"p"}}`,
		})
	query := NewIssuesQuery(s)
	open, openErr := query.Open(t.Context(), []string{"p"})
	all, allErr := query.All(t.Context(), []string{"p"})
	if openErr != nil || allErr != nil {
		t.Fatalf("openErr=%v allErr=%v", openErr, allErr)
	}
	if len(open) != 1 || open[0].Identifier != "SPA-1" {
		t.Errorf("Open = %+v, want only SPA-1", open)
	}
	if len(all) != 2 || all[0].Identifier != "SPA-1" ||
		all[1].Identifier != "SPA-2" {
		t.Errorf("All = %+v, want SPA-1 and SPA-2", all)
	}
}
