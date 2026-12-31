package linear

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/testutil"
	"github.com/spacelions/zhongkui/internal/tracker"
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

// TestPollWriteError verifies that a refused SQLite write returns an error
// rather than a tracker service failure.
func TestPollWriteError(t *testing.T) {
	s, home := opened(t)
	if _, err := database(t, home).ExecContext(t.Context(),
		`create trigger refuse_issues before insert on issues `+
			`begin select raise(abort, 'no'); end`,
	); err != nil {
		t.Fatal(err)
	}
	linKeep := served(t,
		testutil.NewFakeAPI(200, pollIssues([3]string{"a", "SPA-1"})), s)
	failed, err := linKeep.Run(t.Context(), following)
	if err == nil || failed != nil {
		t.Error(failed, err)
	}
}

// TestPollReplayDoesNotDuplicateChanges verifies that replaying a poll from
// an older ChangedSince (as happens if saving the poll record failed) does not
// record the same comment change twice.
func TestPollReplayDoesNotDuplicateChanges(t *testing.T) {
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
	p := tracker.Poll{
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
