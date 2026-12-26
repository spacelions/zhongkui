package store

import (
	"slices"
	"testing"
	"time"
)

// odd would end a statement that took it as its own text, and start another.
const odd = `'?0 ?'); drop table issues; --`

// TestOddValues checks that values with quotes, ?, --, ; and a NUL byte are
// kept in an issue and a pull request, and found whole, also by an ID that has
// them.
func TestOddValues(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	repository, project, identifier := "o/r"+odd, "p"+odd, "SPA-1"+odd
	// A NUL travels in an answer, which is JSON text.
	want := answer{Title: odd + "\x00 after", Comments: [2]string{"\x00", "?"}}
	following := []Followed{
		{Repository: repository, Project: project, Name: odd},
	}
	err := s.Follow(ctx, repository, following,
		IssueAnswer([]Issue{
			{ID: "a" + odd, Identifier: identifier, Project: project, Answer: want},
			{ID: "b", Identifier: "SPA-2", Closed: odd, Answer: want},
		}, time.Now()),
		PullRequestAnswer([]PullRequest{
			{Repository: repository, Number: 1, Answer: want},
			{Repository: repository, Number: 2, Closed: odd, Answer: want},
		}, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	view, pulls, err := ReadList[answer, answer](ctx, s)
	if err != nil || !slices.Equal(view.Following, following) ||
		!slices.Equal(view.Issues, []answer{want}) ||
		!slices.Equal(pulls, []answer{want}) {
		t.Error("ReadList:", view, pulls, err)
	}
	one, err := ReadIssue[answer](ctx, s, identifier)
	closed, closedErr := ReadIssue[answer](ctx, s, "SPA-2")
	if err != nil || one.One.Issue != want || one.One.Left != "" ||
		closedErr != nil || closed.One.Left != odd {
		t.Error("ReadIssue:", one.One, err, closed.One, closedErr)
	}
	issues, err := ReadOpenIssues[answer](ctx, s, []string{project})
	if err != nil || !slices.Equal(issues, []answer{want}) {
		t.Error("ReadOpenIssues:", issues, err)
	}
	open, err := ReadOpenPullRequests[answer](ctx, s, []string{repository})
	if err != nil || !slices.Equal(open, []answer{want}) {
		t.Error("ReadOpenPullRequests:", open, err)
	}
	for number, left := range map[int]string{1: "", 2: odd} {
		for _, name := range []string{repository, "r" + odd} {
			_, got, err := ReadPullRequest[answer, answer](ctx, s, name, number)
			if err != nil || got.PullRequest != want || got.Left != left {
				t.Error("ReadPullRequest:", name, got, err)
			}
		}
	}
	checkNoNUL(t, s, identifier, repository)
}

// checkNoNUL checks that a NUL byte in a value that the database looks a row up
// by is refused, not cut off: nothing is written, and a lookup does not find
// the row whose value ends where the NUL is.
func checkNoNUL(t *testing.T, s Store, identifier, repository string) {
	t.Helper()
	ctx := t.Context()
	const rows = `select id from issues
		union all select repository from pull_requests`
	before := column(t, s.db, rows)
	_, lookedUp := ReadIssue[answer](ctx, s, identifier+"\x00")
	_, _, asked := ReadPullRequest[answer, answer](ctx, s, repository+"\x00", 1)
	for name, err := range map[string]error{
		"an issue": s.Keep(ctx, []Issue{{ID: "c\x00"}}, time.Now()),
		"a pull request": s.KeepPullRequests(ctx,
			[]PullRequest{{Repository: "o/r\x00", Number: 3}}, time.Now()),
		"an identifier looked up": lookedUp,
		"a repository looked up":  asked,
	} {
		if err == nil {
			t.Error("a NUL went through:", name)
		}
	}
	if after := column(t, s.db, rows); !slices.Equal(before, after) {
		t.Error("written:", after)
	}
}
