package tracker

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
)

func pollIssues(each ...[3]string) string {
	nodes := make([]string, 0, len(each))
	for _, i := range each {
		nodes = append(nodes, `{"id":"`+i[0]+`","identifier":"`+i[1]+
			`","project":{"id":"p","name":"one"}`+i[2]+`}`)
	}
	return `{"data":{"list":{"pageInfo":{},"nodes":[` +
		strings.Join(nodes, ",") + `]}}}`
}

func openIdentifiers(t *testing.T, s store.Store) []string {
	t.Helper()
	open, err := NewIssuesQuery(s).Open(t.Context(), []string{"p"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, i := range open {
		ids = append(ids, i.Identifier)
	}
	slices.Sort(ids)
	return ids
}

// TestPollCommandChangesAndFailure verifies incremental polling with
// ChangedSince, removal of closed/missing issues, and that a 500 failure
// leaves stored issues unchanged.
func TestPollCommandChangesAndFailure(t *testing.T) {
	s, _ := opened(t)
	api := testutil.NewFakeAPI(500, "{}")
	lin := served(t, api, s)
	api.RespondOnce(200, pollIssues(
		[3]string{"a", "SPA-1"}, [3]string{"b", "SPA-2"},
		[3]string{"c", "SPA-3"},
	))
	polled(t, lin, following)
	if open := openIdentifiers(t, s); !slices.Equal(
		open, []string{"SPA-1", "SPA-2", "SPA-3"},
	) {
		t.Fatal("kept by the first poll:", open)
	}
	api.Take()
	api.RespondOnce(200, pollIssues([3]string{"c", "SPA-3"}))
	api.RespondOnce(200, pollIssues(
		[3]string{"a", "SPA-1", `,"state":{"type":"completed"}`},
	))
	p := Poll{
		Projects:     []string{"p"},
		ChangedSince: time.Date(2026, 1, 2, 2, 4, 5, 0, time.UTC),
	}
	polled(t, lin, p)
	requests := api.Take()
	if len(requests) != 2 ||
		!strings.Contains(requests[0].String(), "2026-01-02T02:04:05Z") {
		t.Error("requests:", requests)
	}
	if open := openIdentifiers(t, s); !slices.Equal(open, []string{"SPA-3"}) {
		t.Error("open:", open)
	}
	failed, err := lin.Run(t.Context(), p)
	if err != nil || failed == nil || !strings.Contains(failed.Reason, "500") {
		t.Error(failed, err)
	}
	if open := openIdentifiers(t, s); !slices.Equal(open, []string{"SPA-3"}) {
		t.Error("kept without an answer:", open)
	}
}

// TestPollCommandCorruptAndWriteErrors verifies corrupt stored rows (open or
// finished) and refused writes return errors rather than service failures.
func TestPollCommandCorruptAndWriteErrors(t *testing.T) {
	sOpen, _ := opened(t, [5]string{"b", "SPA-2", "p", "", "no JSON"})
	linOpen := served(t, testutil.NewFakeAPI(200, pollIssues()), sOpen)
	if _, err := linOpen.Run(t.Context(), following); err == nil {
		t.Error("expected error on corrupt open issue")
	}

	sClosed, _ := opened(t,
		[5]string{"a", "SPA-1", "p", "finished", "no JSON"},
	)
	linClosed := served(t, testutil.NewFakeAPI(200, titled), sClosed)
	if _, err := linClosed.Run(t.Context(), following); err == nil {
		t.Error("expected error on corrupt finished issue")
	}

	sKeep, home := opened(t)
	if _, err := database(t, home).ExecContext(t.Context(),
		`create trigger refuse_issues before insert on issues `+
			`begin select raise(abort, 'no'); end`,
	); err != nil {
		t.Fatal(err)
	}
	linKeep := served(t,
		testutil.NewFakeAPI(200, pollIssues([3]string{"a", "SPA-1"})), sKeep)
	failed, err := linKeep.Run(t.Context(), following)
	if err == nil || failed != nil {
		t.Error(failed, err)
	}
}

// TestPollCommandReplayDoesNotDuplicateChanges verifies that replaying a poll
// from an older ChangedSince (as happens if saving the poll record failed)
// does not record the same comment change twice.
func TestPollCommandReplayDoesNotDuplicateChanges(t *testing.T) {
	s, home := opened(t, [5]string{
		"a", "SPA-1", "p", "",
		`{"id":"a","identifier":"SPA-1","project":{"id":"p"}}`,
	})
	api := testutil.NewFakeAPI(200, pollIssues([3]string{
		"a", "SPA-1",
		`,"comments":{"nodes":[{"id":"c","createdAt":"2099-01-01T00:00:00Z"}]}`,
	}))
	lin := served(t, api, s)
	responded := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	p := Poll{
		Projects:     []string{"p"},
		From:         map[string]time.Time{"p": responded},
		ChangedSince: responded.Add(-time.Hour),
	}
	for range 2 {
		polled(t, lin, p)
		requests := api.Take()
		changes := column(t, home, `select kind from changes`)
		if len(requests) == 0 ||
			!strings.Contains(requests[0].String(), "2026-01-02T02:04:05Z") ||
			!slices.Equal(changes, []string{"comment"}) {
			t.Error(changes, requests)
		}
	}
}

// TestPollCommandFailureDetails verifies rate-limit Retry-After and redirect
// responses preserve all Failure fields.
func TestPollCommandFailureDetails(t *testing.T) {
	s, _ := opened(t)
	limited := testutil.NewFakeAPI(429, `{"message":"no"}`)
	limited.Header("Retry-After", "90")
	moved := testutil.NewFakeAPI(200, "{}")
	moved.Redirect(301, "https://example.com/graphql", "{}")
	for name, c := range map[string]struct {
		api        *testutil.FakeAPI
		reason     string
		redirected bool
	}{
		"limited":    {limited, "429", false},
		"redirected": {moved, "redirect", true},
	} {
		lin := served(t, c.api, s)
		failed, err := lin.Run(t.Context(), following)
		if err != nil || failed == nil ||
			!strings.Contains(failed.Reason, c.reason) ||
			failed.BackOff == c.redirected ||
			failed.Until.IsZero() == !c.redirected ||
			failed.Redirected != c.redirected {
			t.Error(name, failed, err)
		}
	}
}
