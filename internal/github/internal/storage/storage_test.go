package storage

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/github/internal/changes"
	"github.com/spacelions/zhongkui/internal/github/internal/client"
	"github.com/spacelions/zhongkui/internal/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/github/internal/response"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
)

// opened returns a store in a home of its own.
func opened(t *testing.T) store.Store {
	t.Helper()
	s := store.New(t.TempDir())
	err := s.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

// column returns the one column of what query selects from s.
func column(t *testing.T, s store.Store, query string) []string {
	t.Helper()
	var all []string
	err := s.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		return tables.DB(tx).NewRaw(query).Scan(ctx, &all)
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// raw keeps in s what each statement writes, as the poll would.
func raw(t *testing.T, s store.Store, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		err := s.Keep(t.Context(),
			tables.Does(tables.Queries().NewRaw(statement)))
		if err != nil {
			t.Fatal(err)
		}
	}
}

// kept keeps with s what a poll that began at asked brought: these pull
// requests and changes, marks and main branches.
func kept(
	t *testing.T, s store.Store, pullRequests []response.GitHubPullRequest,
	changed []changes.Change, seen map[string]string,
	branches map[string]mainbranch.Summary,
) {
	t.Helper()
	err := Keep(t.Context(), s, client.Result{
		PullRequests: pullRequests, Seen: seen, Main: branches,
	}, changed, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
}

// TestKeepAndRead checks that Keep keeps the pull requests, the changes, the
// marks of what was seen and main metadata with a known SHA in one write, and
// that Known, Open, One, These and MainBranches read them back.
func TestKeepAndRead(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	open, seen, err := Known(ctx, s, []string{"o/r"})
	branches, branchesErr := MainBranches(ctx, s)
	if err != nil || branchesErr != nil || len(open) != 0 || seen != nil ||
		branches != nil {
		t.Errorf("before a poll: %v, %v, %v, %v, %v",
			open, seen, err, branches, branchesErr)
	}
	first := response.GitHubPullRequest{ID: "P1", Number: 1, State: "OPEN"}
	first.Repository.NameWithOwner = "o/r"
	merged := response.GitHubPullRequest{ID: "P2", Number: 2, State: "MERGED"}
	merged.Repository.NameWithOwner = "o/r"
	kept(t, s, []response.GitHubPullRequest{first, merged},
		[]changes.Change{{Item: "P1", Kind: "comment", Text: "hello"}},
		map[string]string{"P1": "m1"},
		map[string]mainbranch.Summary{"o/r": {SHA: "abc"}, "o/s": {}})
	open, seen, err = Known(ctx, s, []string{"o/r"})
	branches, branchesErr = MainBranches(ctx, s)
	_, okS := branches["o/s"]
	if err = errors.Join(err, branchesErr); err != nil || len(open) != 1 ||
		open[0].ID != "P1" || branches["o/r"].SHA != "abc" || okS ||
		seen["P1"] != "m1" {
		t.Errorf("open %+v, branches %+v, seen %v: %v", open, branches, seen,
			err)
	}
	got, gotBranches, err := Open(ctx, s, []string{"o/r"})
	if err != nil || len(got) != 1 || got[0].ID != "P1" ||
		gotBranches["o/r"].SHA != "abc" {
		t.Errorf("Open: %+v, %+v, %v", got, gotBranches, err)
	}
	one, found, gotBranches, err := One(ctx, s, "o/r", 2)
	if err != nil || !found || one.State != "MERGED" ||
		gotBranches["o/r"].SHA != "abc" {
		t.Errorf("One: %+v, %v, %+v, %v", one, found, gotBranches, err)
	}
	if _, found, _, err = One(ctx, s, "o/r", 9); err != nil || found {
		t.Errorf("One of a missing one: %v, %v", found, err)
	}
	these, err := These(ctx, s, []response.GitHubPullRequest{first, merged})
	if err != nil || len(these) != 2 {
		t.Errorf("These: %+v, %v", these, err)
	}
	if changes := column(t, s, `select item || kind || new_value
		from changes`); !slices.Equal(changes, []string{"P1commenthello"}) {
		t.Errorf("changes: %q", changes)
	}
	// With no pull request, These does not ask the database, closed or not.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	none, err := These(ctx, s, nil)
	if err != nil || none != nil {
		t.Errorf("These of none: %+v, %v", none, err)
	}
}

// TestKeepNothingOnError checks that a pull request that cannot be encoded
// keeps nothing of the poll.
func TestKeepNothingOnError(t *testing.T) {
	s := opened(t)
	good := response.GitHubPullRequest{ID: "P1", Number: 1}
	good.Repository.NameWithOwner = "o/r"
	bad := good
	bad.Number, bad.UpdatedAt = 2, time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	err := Keep(t.Context(), s, client.Result{
		PullRequests: []response.GitHubPullRequest{good, bad},
		Seen:         map[string]string{"P1": "m1"},
	}, []changes.Change{{Item: "P1", Kind: "comment"}}, time.Now())
	rows := column(t, s, `select count(*) from pull_requests
		union all select count(*) from changes
		union all select count(*) from github_polls`)
	if err == nil || !slices.Equal(rows, []string{"0", "0", "0"}) {
		t.Error("kept:", rows, err)
	}
}

// TestSameRowsStay checks that a poll writes a pull request's row only when
// it changes it.
func TestSameRowsStay(t *testing.T) {
	s := opened(t)
	pull := response.GitHubPullRequest{ID: "P1", Number: 1, Title: "one"}
	pull.Repository.NameWithOwner = "o/r"
	keep := func() int {
		t.Helper()
		kept(t, s, []response.GitHubPullRequest{pull}, nil, nil, nil)
		// The count is that of the store's one connection, since it opened.
		total := column(t, s, "select total_changes()")
		changes, err := strconv.Atoi(total[0])
		if err != nil {
			t.Fatal(err)
		}
		return changes
	}
	before := keep()
	var written []int
	for _, change := range []func(){
		func() {},
		func() { pull.State = "MERGED" },
		func() { pull.Title = "two" },
		func() { pull.Repository.NameWithOwner = "O/R" },
	} {
		change()
		after := keep()
		written = append(written, after-before)
		before = after
	}
	// Each time the two rows of github_polls are written, and the row that
	// changed.
	want := []int{2, 3, 3, 3}
	if !slices.Equal(written, want) {
		t.Error(written)
	}
}

// TestBrokenPollRows checks that marks and main metadata that do not decode
// fail their reads.
func TestBrokenPollRows(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	raw(t, s, `insert into github_polls values ('seen', 'x'),
		('main_branches', '{"o/r":"x"}')`)
	_, _, seenErr := Known(ctx, s, []string{"o/r"})
	_, branchesErr := MainBranches(ctx, s)
	if seenErr == nil || branchesErr == nil {
		t.Error("no error:", seenErr, branchesErr)
	}
	raw(t, s, `update github_polls set value = 'x'
		where name = 'main_branches'`)
	if _, branchesErr := MainBranches(ctx, s); branchesErr == nil {
		t.Error("no error for the whole row")
	}
}

// TestBrokenRows checks that a stored pull request that does not decode
// fails each read.
func TestBrokenRows(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	raw(t, s, `insert into pull_requests values ('o/r', 1, '', 'no JSON')`)
	broken := response.GitHubPullRequest{Number: 1}
	broken.Repository.NameWithOwner = "o/r"
	_, _, knownErr := Known(ctx, s, []string{"o/r"})
	_, _, openErr := Open(ctx, s, []string{"o/r"})
	_, _, _, oneErr := One(ctx, s, "o/r", 1)
	_, theseErr := These(ctx, s, []response.GitHubPullRequest{broken})
	for name, err := range map[string]error{
		"Known": knownErr, "Open": openErr, "One": oneErr, "These": theseErr,
	} {
		if err == nil {
			t.Error(name, "no error")
		}
	}
}

// odd would end a statement that took it as its own text, and start another.
const odd = `'?0 ?'); drop table pull_requests; --`

// TestOddValues checks that pull requests of repositories whose names have
// quotes, ?, --, ; and other cases are kept and found whole, and that a NUL
// byte in a repository's name is refused, not cut off.
func TestOddValues(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	var pullRequests []response.GitHubPullRequest
	for _, name := range []string{"o/r" + odd, "o/s"} {
		p := response.GitHubPullRequest{
			ID: name, Number: 1, Title: odd + "\x00 after",
		}
		p.Repository.NameWithOwner = name
		pullRequests = append(pullRequests, p)
	}
	seen := map[string]string{odd + "\x00": odd + "\x00"}
	branches := map[string]mainbranch.Summary{"o/r" + odd: {SHA: odd + "\x00"}}
	kept(t, s, pullRequests, nil, seen, branches)
	upper := strings.ToUpper("o/r" + odd)
	cut := pullRequests[0]
	cut.Repository.NameWithOwner += "\x00"
	open, gotBranches, err := Open(ctx, s, []string{upper, "o/s"})
	one, found, _, oneErr := One(ctx, s, "o/r"+odd, 1)
	these, theseErr := These(ctx, s, pullRequests)
	if err = errors.Join(err, oneErr, theseErr); err != nil ||
		len(open) != 2 || !found || one.Title != odd+"\x00 after" ||
		len(these) != 2 {
		t.Error(open, one, found, these, err)
	}
	_, _, openNUL := Open(ctx, s, []string{"o/r" + odd + "\x00"})
	_, _, _, oneNUL := One(ctx, s, "o/r"+odd+"\x00", 1)
	_, theseNUL := These(ctx, s, []response.GitHubPullRequest{cut})
	if openNUL == nil || oneNUL == nil || theseNUL == nil {
		t.Error("a NUL went through:", openNUL, oneNUL, theseNUL)
	}
	_, gotSeen, seenErr := Known(ctx, s, nil)
	if seenErr != nil || !maps.Equal(gotSeen, seen) ||
		!maps.EqualFunc(gotBranches, branches, sameSHA) {
		t.Error("seen and main:", gotSeen, gotBranches, seenErr)
	}
	err = Keep(ctx, s, client.Result{
		PullRequests: []response.GitHubPullRequest{cut},
	}, nil, time.Now())
	if err == nil {
		t.Error("a NUL was kept")
	}
	if rows := column(t, s, `select repository from pull_requests`); len(
		rows,
	) != 2 {
		t.Error("written:", rows)
	}
}

// sameSHA says whether a and b name one commit.
func sameSHA(a, b mainbranch.Summary) bool { return a.SHA == b.SHA }
