package linear

import (
	"context"
	"errors"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/sharedkernel"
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

type memIssueStore struct {
	issues  map[string]tracker.Issue
	changes []tracker.Change
	openErr error
	byIDErr error
	saveErr error
}

func newMemIssueStore(initial ...tracker.Issue) *memIssueStore {
	m := &memIssueStore{issues: map[string]tracker.Issue{}}
	for _, iss := range initial {
		m.issues[iss.ID()] = iss
	}
	return m
}

func (m *memIssueStore) Open(_ context.Context, projects []string) ([]tracker.Issue, error) {
	if m.openErr != nil {
		return nil, m.openErr
	}
	var out []tracker.Issue
	for _, iss := range m.issues {
		if iss.Closed() == tracker.ClosedNone && slices.Contains(projects, iss.Project().ID) {
			out = append(out, iss)
		}
	}
	slices.SortFunc(out, func(a, b tracker.Issue) int {
		return strings.Compare(a.ID(), b.ID())
	})
	return out, nil
}

func (m *memIssueStore) ByID(_ context.Context, ids []string) ([]tracker.Issue, error) {
	if m.byIDErr != nil {
		return nil, m.byIDErr
	}
	var out []tracker.Issue
	for _, id := range ids {
		if iss, ok := m.issues[id]; ok {
			out = append(out, iss)
		}
	}
	return out, nil
}

func (m *memIssueStore) Save(
	_ context.Context, issues []tracker.Issue, changed []tracker.Change, _ time.Time,
) error {
	if m.saveErr != nil {
		return m.saveErr
	}
	if m.issues == nil {
		m.issues = map[string]tracker.Issue{}
	}
	for _, iss := range issues {
		m.issues[iss.ID()] = iss
	}
	m.changes = append(m.changes, changed...)
	return nil
}

func mustTestIssue(t *testing.T, f tracker.IssueFields) tracker.Issue {
	t.Helper()
	iss, err := tracker.NewIssue(f)
	if err != nil {
		t.Fatal(err)
	}
	return iss
}

// TestUsers checks that Of sends the key it is handed and returns whose it is,
// that a refused key gives refused and no error, and that any other failure is
// an error and not a refusal.
func TestUsers(t *testing.T) {
	api := testutil.NewFakeAPI(200, `{"data":{"viewer":{"name":"Ada"}}}`)
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	query := NewUsers(server.URL)
	name, refused, err := query.Of(t.Context(), "a-key")
	requests := api.Take()
	if err != nil || name != "Ada" || refused || len(requests) != 1 ||
		requests[0].Header.Get("Authorization") != "a-key" {
		t.Errorf("Of = %q, %v, %v, requests %v", name, refused, err, requests)
	}
	api.Respond(401, "{}")
	name, refused, err = query.Of(t.Context(), "a-key")
	if err != nil || name != "" || !refused {
		t.Errorf("Of a refused key = %q, %v, %v; want refused", name, refused, err)
	}
	api.Respond(500, "{}")
	name, refused, err = query.Of(t.Context(), "a-key")
	if err == nil || name != "" || refused {
		t.Errorf("Of on a server error = %q, %v, %v; want an error", name, refused, err)
	}
}

// TestProjects checks that All and Linking each get the key afresh with the
// function they were made with, send it, ask about the repository they are
// given, reject non-two-segment repositories before reading the key, and
// return Linear's projects.
func TestProjects(t *testing.T) {
	api := testutil.NewFakeAPI(200, "{}")
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	gets := 0
	query := NewProjects(server.URL,
		func(context.Context) (string, error) {
			gets++
			return "key-" + strconv.Itoa(gets), nil
		})
	api.RespondOnce(200, list(`{"id":"p","name":"n"}`, last))
	all, err := query.All(t.Context())
	if err != nil || len(all) != 1 || all[0] != (tracker.Project{ID: "p", Name: "n"}) {
		t.Errorf("All = %v, %v", all, err)
	}
	repo := mustRepo(t, "o/r")
	api.RespondOnce(200, list(
		`{"issue":{"id":"a","project":{"id":"p","name":"n"}}}`, last,
	))
	linking, err := query.Linking(t.Context(), repo)
	if err != nil || len(linking) != 1 || linking["a"] != (tracker.Project{ID: "p", Name: "n"}) {
		t.Errorf("Linking = %v, %v", linking, err)
	}
	for _, bad := range []sharedkernel.Repository{{}, mustRepo(t, "o/r/sub")} {
		if _, err := query.Linking(t.Context(), bad); err == nil ||
			err.Error() != "asking Linear which issues link the pull requests: invalid repository" {
			t.Errorf("Linking(%q) = %v", bad.String(), err)
		}
	}
	requests := api.Take()
	if gets != 2 || len(requests) != 2 {
		t.Fatalf("%d keys got for requests %v", gets, requests)
	}
	for i, r := range requests {
		if want := "key-" + strconv.Itoa(i+1); r.Header.Get("Authorization") != want {
			t.Errorf("request %d without %s: %v", i, want, r)
		}
	}
	if !strings.Contains(requests[1].String(), "//github.com/o/r/pull/") {
		t.Errorf("Linking asked about another repository: %v", requests[1])
	}
}

func mustRepo(t *testing.T, raw string) sharedkernel.Repository {
	t.Helper()
	repo, err := sharedkernel.ParseRepository(raw)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

// TestProjectsWithoutKey checks that the key function's error is returned as
// it is and nothing is sent.
func TestProjectsWithoutKey(t *testing.T) {
	api := testutil.NewFakeAPI(200, "{}")
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	none := errors.New("no Linear key")
	query := NewProjects(server.URL,
		func(context.Context) (string, error) { return "", none })
	_, allErr := query.All(t.Context())
	_, linkingErr := query.Linking(t.Context(), mustRepo(t, "o/r"))
	if !errors.Is(allErr, none) || !errors.Is(linkingErr, none) {
		t.Errorf("All: %v, Linking: %v", allErr, linkingErr)
	}
	if requests := api.Take(); len(requests) != 0 {
		t.Errorf("requests without a key: %v", requests)
	}
}

func served(t *testing.T, api *testutil.FakeAPI, s IssueStore) Poll {
	t.Helper()
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	return NewPoll(server.URL, func(context.Context) (string, error) {
		return "a-key", nil
	}, s)
}

func polled(t *testing.T, command Poll, poll tracker.Poll) {
	t.Helper()
	failure, err := command.Run(t.Context(), poll)
	if err != nil || failure != nil {
		t.Fatal(err, failure)
	}
}

var following = tracker.Poll{Projects: []string{"p"}}

// TestPoll checks what a poll brings: changes since the time it is given, and
// by ID the kept open issues that are no longer listed, one that Linear does
// not return archived via WithArchivedAt, all asked with the key.
func TestPoll(t *testing.T) {
	s := newMemIssueStore(
		mustTestIssue(t, tracker.IssueFields{ID: "a", Identifier: "SPA-1", Project: tracker.Project{ID: "p"}}),
		mustTestIssue(t, tracker.IssueFields{ID: "b", Identifier: "SPA-2", Project: tracker.Project{ID: "p"}}),
		mustTestIssue(t, tracker.IssueFields{ID: "c", Identifier: "SPA-3", Project: tracker.Project{ID: "p"}}),
	)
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
	if s.issues["a"].Closed() != tracker.ClosedFinished ||
		s.issues["b"].Closed() != tracker.ClosedArchived ||
		s.issues["c"].Closed() != tracker.ClosedNone {
		t.Errorf("closed = a:%q b:%q c:%q",
			s.issues["a"].Closed(), s.issues["b"].Closed(), s.issues["c"].Closed())
	}
}

// TestPollFails checks that without a key, an invalid payload, or a response
// failure, a poll returns a failure and saves nothing.
func TestPollFails(t *testing.T) {
	s := newMemIssueStore(
		mustTestIssue(t, tracker.IssueFields{ID: "a", Identifier: "SPA-1", Project: tracker.Project{ID: "p"}}),
	)
	api := testutil.NewFakeAPI(500, "{}")
	command := served(t, api, s)
	for _, first := range []string{"", list("", last)} {
		if first != "" {
			api.RespondOnce(200, first)
		}
		failure, err := command.Run(t.Context(), following)
		if err != nil || failure == nil || !strings.Contains(failure.Reason, "500") {
			t.Error(failure, err)
		}
	}
	api.RespondOnce(200, list(`{"id":"b"},null`, last))
	failure, err := command.Run(t.Context(), following)
	if err != nil || failure == nil || !strings.Contains(failure.Reason, "without an ID") {
		t.Error(failure, err)
	}
	api.RespondOnce(200, list(`{"id":"a","archivedAt":"not-a-date","project":{"id":"p"}}`, last))
	failure, err = command.Run(t.Context(), following)
	if err != nil || failure == nil || !strings.Contains(failure.Reason, "archivedAt") {
		t.Error(failure, err)
	}
	api.RespondOnce(200, list(
		`{"id":"a","title":"good","project":{"id":"p"}},{"id":" ","project":{"id":"p"}}`,
		last,
	))
	failure, err = command.Run(t.Context(), following)
	if err != nil || failure == nil || !strings.Contains(failure.Reason, "empty ID") {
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
	if len(s.issues) != 1 || s.issues["a"].ID() != "a" {
		t.Error("saved without a valid response:", s.issues)
	}
}

var titled = list(`{"id":"a","title":"new","project":{"id":"p","name":"one"}}`, last)

// TestPollHistory checks that a change asks for the history, that a poll
// without a response to it saves nothing, and that a comment asks for none.
func TestPollHistory(t *testing.T) {
	s := newMemIssueStore(
		mustTestIssue(t, tracker.IssueFields{
			ID: "a", Identifier: "SPA-1", Title: "old", Project: tracker.Project{ID: "p"},
		}),
	)
	poll := following
	poll.From, poll.Asked = map[string]time.Time{"p": {}}, time.Now()
	api := testutil.NewFakeAPI(200, titled)
	api.On("history(", 500, "{}")
	command := served(t, api, s)
	failure, err := command.Run(t.Context(), poll)
	if err != nil || failure == nil ||
		!strings.HasPrefix(failure.Reason, "asking Linear for the history of issues: ") ||
		len(s.changes) != 0 {
		t.Error(failure, err, s.changes)
	}
	api.Take()
	api.Respond(200, list(`{"id":"a","title":"old","project":{"id":"p"},`+
		`"comments":{"nodes":[{"id":"c","createdAt":"2099-01-01T00:00:00Z"}]}}`, last))
	polled(t, command, poll)
	if requests := api.Take(); len(requests) != 1 ||
		len(s.changes) != 1 || s.changes[0].Kind != "comment" {
		t.Error(requests, s.changes)
	}
}

// TestPollStoreReadErrors checks that errors from IssueStore.Open and ByID
// propagate as store errors rather than tracker failures.
func TestPollStoreReadErrors(t *testing.T) {
	openErr := errors.New("open failed")
	command := served(t, testutil.NewFakeAPI(200, titled), &memIssueStore{openErr: openErr})
	if failure, err := command.Run(t.Context(), following); !errors.Is(err, openErr) || failure != nil {
		t.Error("open:", failure, err)
	}
	byIDErr := errors.New("byID failed")
	command = served(t, testutil.NewFakeAPI(200, titled), &memIssueStore{byIDErr: byIDErr})
	if failure, err := command.Run(t.Context(), following); !errors.Is(err, byIDErr) || failure != nil {
		t.Error("byID:", failure, err)
	}
}

// TestPollFailure checks that a poll that got no response tells, in zk's
// words, when Linear said to ask again, whether to back off, and a redirect,
// and that a refused key, a refusal to read and a missing key do neither.
func TestPollFailure(t *testing.T) {
	for name, c := range map[string]struct {
		status              int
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
			api := testutil.NewFakeAPI(c.status, `{}`)
			if c.redirected {
				api.Redirect(c.status, "https://example.com/graphql", `{}`)
			}
			api.Header("Retry-After", c.wait)
			before := time.Now()
			failure, err := served(t, api, newMemIssueStore()).Run(t.Context(), following)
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
	command := served(t, testutil.NewFakeAPI(200, list("", last)), newMemIssueStore())
	command.key = func(context.Context) (string, error) {
		return "", errors.New("no Linear key")
	}
	failure, err := command.Run(t.Context(), following)
	if err != nil || failure == nil || *failure != (tracker.Failure{Reason: "no Linear key"}) {
		t.Error("without a key:", failure, err)
	}
}
