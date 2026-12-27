package store

import (
	"slices"
	"testing"
)

// odd would end a statement that took it as its own text, and start another.
const odd = `'?0 ?'); drop table issues; --`

// TestOddValues checks that values with quotes, ?, --, ; and a NUL byte are
// kept in an issue and a pull request, and found whole, also by an ID that has
// them: a project's, or a repository's name.
func TestOddValues(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	repository, project, identifier := "o/r"+odd, "p"+odd, "SPA-1"+odd
	// A NUL travels in an answer, which is JSON text.
	want := answer{Title: odd + "\x00 after", Comments: [2]string{"\x00", "?"}}
	following := []Followed{
		{Repository: repository, Project: project, Name: odd},
	}
	err := s.Follow(ctx, repository, following)
	if err == nil {
		err = s.KeepLook(ctx, Linear, Look{Following: following, Failure: odd},
			IssueAnswer([]Issue{
				{
					ID: "a" + odd, Identifier: identifier, Project: project,
					Answer: want,
				},
				{ID: "b", Identifier: "SPA-2", Closed: odd, Answer: want},
			}),
			PullRequestAnswer([]PullRequest{
				{Repository: repository, Number: 1, Answer: want},
				{Repository: repository, Number: 2, Closed: odd, Answer: want},
			}))
	}
	if err != nil {
		t.Fatal(err)
	}
	view, pullRequests, err := ReadList[answer, answer](ctx, s)
	if err != nil || !slices.Equal(view.Following, following) ||
		!slices.Equal(view.Issues, []answer{want}) ||
		!slices.Equal(pullRequests, []answer{want}) {
		t.Error("ReadList:", view, pullRequests, err)
	}
	// What the reads of the open ones leave out, as it is in its column.
	for query, stored := range map[string]string{
		`select identifier from issues where id <> 'b'`:     identifier,
		`select closed from issues where id = 'b'`:          odd,
		`select closed from pull_requests where number = 2`: odd,
	} {
		if got := column(t, s.db, query); !slices.Equal(got, []string{stored}) {
			t.Errorf("%s: %q", query, got)
		}
	}
	issues, err := ReadOpenIssues[answer](ctx, s, []string{project})
	if err != nil || !slices.Equal(issues, []answer{want}) {
		t.Error("ReadOpenIssues:", issues, err)
	}
	open, err := ReadOpenPullRequests[answer](ctx, s, []string{repository})
	if err != nil || !slices.Equal(open, []answer{want}) {
		t.Error("ReadOpenPullRequests:", open, err)
	}
	// Those with these keys, open or not.
	both := []answer{want, want}
	byID, err := ReadIssues[answer](ctx, s, []string{"a" + odd, "b"})
	if err != nil || !slices.Equal(byID, both) {
		t.Error("ReadIssues:", byID, err)
	}
	byNumber, err := ReadPullRequests[answer](ctx, s, []PullRequest{
		{Repository: repository, Number: 1},
		{Repository: repository, Number: 2},
	})
	if err != nil || !slices.Equal(byNumber, both) {
		t.Error("ReadPullRequests:", byNumber, err)
	}
	checkOddChange(t, s)
	checkNoNUL(t, s, project, repository)
}

// checkOddChange checks that a change keeps the odd text, without its NUL bytes
// in the columns with text by others.
func checkOddChange(t *testing.T, s Store) {
	t.Helper()
	text := odd + "\x00 after"
	err := s.KeepLook(t.Context(), Linear, Look{}, ChangeAnswer([]Change{{
		Service: Linear, Item: "a" + odd, Kind: "title",
		Old: text, New: text, Who: text, Link: text,
	}}))
	got := column(t, s.db, `select item || kind || old_value || new_value ||
		who || link from changes`)
	left := odd + " after"
	want := "a" + odd + "title" + left + left + left + left
	if err != nil || !slices.Equal(got, []string{want}) {
		t.Errorf("a change: %q, %v", got, err)
	}
}

// checkNoNUL checks that a NUL byte in a value that the database looks a row up
// by is refused, not cut off: nothing is written, and a lookup does not find
// the row whose value ends where the NUL is.
func checkNoNUL(t *testing.T, s Store, project, repository string) {
	t.Helper()
	ctx := t.Context()
	const rows = `select id from issues
		union all select repository from pull_requests
		union all select item from changes`
	before := column(t, s.db, rows)
	_, lookedUp := ReadOpenIssues[answer](ctx, s, []string{project + "\x00"})
	_, asked := ReadOpenPullRequests[answer](ctx, s, []string{repository + "\x00"})
	_, byID := ReadIssues[answer](ctx, s, []string{"b\x00"})
	_, byIdent := ReadIssuesByIdentifier[answer](ctx, s, "SPA-1\x00")
	_, byNumber := ReadPullRequests[answer](ctx, s,
		[]PullRequest{{Repository: repository + "\x00", Number: 1}})
	_, bySnapRepo := ReadPullRequestSnapshot[answer, answer](
		ctx, s, repository+"\x00", 1, nil,
	)
	_, bySnapIdent := ReadPullRequestSnapshot[answer, answer](
		ctx, s, repository, 1, func(answer) string { return "SPA-1\x00" },
	)
	for name, err := range map[string]error{
		"an issue": s.KeepLook(ctx, Linear, Look{},
			IssueAnswer([]Issue{{ID: "c\x00"}})),
		"a pull request": s.KeepLook(ctx, GitHub, Look{},
			PullRequestAnswer([]PullRequest{{Repository: "o/r\x00", Number: 3}})),
		"a change's item": s.KeepLook(ctx, Linear, Look{},
			ChangeAnswer([]Change{{Service: Linear, Item: "c\x00"}})),
		"a project looked up":    lookedUp,
		"a repository looked up": asked,
		"an issue's ID":          byID,
		"an issue's identifier":  byIdent,
		"a pull request's key":   byNumber,
		"a snapshot repository":  bySnapRepo,
		"a snapshot identifier":  bySnapIdent,
	} {
		if err == nil {
			t.Error("a NUL went through:", name)
		}
	}
	if after := column(t, s.db, rows); !slices.Equal(before, after) {
		t.Error("written:", after)
	}
}
