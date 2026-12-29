package storage

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/github/internal/changes"
	"github.com/spacelions/zhongkui/internal/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/github/internal/response"
	"github.com/spacelions/zhongkui/internal/store"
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

// read runs one read of s.
func read(
	t *testing.T, s store.Store, do func(context.Context, bun.IDB) error,
) {
	t.Helper()
	if err := s.Read(t.Context(), do); err != nil {
		t.Fatal(err)
	}
}

// TestKeepAndRead checks that what Keep returns keeps the pull requests, the
// changes, the marks of what was seen and main metadata with a known SHA in
// one write, and that Open, One, These, Seen and Main read them back.
func TestKeepAndRead(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	read(t, s, func(ctx context.Context, db bun.IDB) error {
		seen, err := Seen(ctx, db)
		branches, branchesErr := MainBranches(ctx, db)
		if err != nil || branchesErr != nil || seen != nil || branches != nil {
			t.Errorf("before a poll: %v, %v, %v, %v", seen, err, branches, branchesErr)
		}
		return nil
	})
	open := response.GitHubPullRequest{ID: "P1", Number: 1, State: "OPEN"}
	open.Repository.NameWithOwner = "o/r"
	merged := response.GitHubPullRequest{ID: "P2", Number: 2, State: "MERGED"}
	merged.Repository.NameWithOwner = "o/r"
	writes, err := Keep(
		[]response.GitHubPullRequest{open, merged},
		[]changes.Change{{Item: "P1", Kind: "comment", Text: "hello"}},
		time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		map[string]string{"P1": "m1"},
		map[string]mainbranch.Summary{"o/r": {SHA: "abc"}, "o/s": {}},
	)
	if err == nil {
		err = s.KeepPoll(ctx, store.GitHub, store.Poll{}, writes...)
	}
	if err != nil {
		t.Fatal(err)
	}
	read(t, s, func(ctx context.Context, db bun.IDB) error {
		branches, err := MainBranches(ctx, db)
		seen, seenErr := Seen(ctx, db)
		_, okS := branches["o/s"]
		if err = errors.Join(err, seenErr); err != nil ||
			branches["o/r"].SHA != "abc" || okS || seen["P1"] != "m1" {
			t.Errorf("branches %+v, seen %v: %v", branches, seen, err)
		}
		return nil
	})
	read(t, s, func(ctx context.Context, db bun.IDB) error {
		got, err := Open(ctx, db, []string{"o/r"})
		if err != nil || len(got) != 1 || got[0].ID != "P1" {
			t.Errorf("Open: %+v, %v", got, err)
		}
		one, found, err := One(ctx, db, "o/r", 2)
		if err != nil || !found || one.State != "MERGED" {
			t.Errorf("One: %+v, %v, %v", one, found, err)
		}
		_, found, err = One(ctx, db, "o/r", 9)
		if err != nil || found {
			t.Errorf("One of a missing one: %v, %v", found, err)
		}
		these, err := These(ctx, db, []response.GitHubPullRequest{open, merged})
		if err != nil || len(these) != 2 {
			t.Errorf("These: %+v, %v", these, err)
		}
		var changes []string
		err = db.NewSelect().Table("changes").
			ColumnExpr("item || kind || new_value").Scan(ctx, &changes)
		if err != nil || !slices.Equal(changes, []string{"P1commenthello"}) {
			t.Errorf("changes: %q, %v", changes, err)
		}
		none, err := These(ctx, db, nil)
		if err != nil || none != nil {
			t.Errorf("These of none: %+v, %v", none, err)
		}
		return nil
	})
}

// TestBrokenPollRows checks that marks and main metadata that do not decode
// fail their reads.
func TestBrokenPollRows(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	rows := []pollRow{
		{Name: seenRow, Value: "x"}, {Name: branchesRow, Value: `{"o/r":"x"}`},
	}
	err := s.KeepPoll(ctx, store.GitHub, store.Poll{},
		store.Does(store.Queries().NewInsert().Model(&rows)))
	if err != nil {
		t.Fatal(err)
	}
	read(t, s, func(ctx context.Context, db bun.IDB) error {
		_, seenErr := Seen(ctx, db)
		_, branchesErr := MainBranches(ctx, db)
		if seenErr == nil || branchesErr == nil {
			t.Error("no error:", seenErr, branchesErr)
		}
		return nil
	})
	rows[1].Value = "x"
	err = s.KeepPoll(ctx, store.GitHub, store.Poll{},
		store.Does(store.Queries().NewInsert().Model(&rows[1]).
			On("CONFLICT (name) DO UPDATE").Set("value = excluded.value")))
	read(t, s, func(ctx context.Context, db bun.IDB) error {
		if _, branchesErr := MainBranches(ctx, db); err != nil || branchesErr == nil {
			t.Error("no error for the whole row:", err, branchesErr)
		}
		return nil
	})
}

// TestBrokenRows checks that a stored pull request that does not decode
// fails each read.
func TestBrokenRows(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	row := map[string]any{
		"repository": "o/r", "number": 1, "closed": "", "pull_request": "no JSON",
	}
	err := s.KeepPoll(ctx, store.GitHub, store.Poll{}, store.Does(
		store.Queries().NewInsert().Model(&row).TableExpr("pull_requests"),
	))
	if err != nil {
		t.Fatal(err)
	}
	broken := response.GitHubPullRequest{Number: 1}
	broken.Repository.NameWithOwner = "o/r"
	read(t, s, func(ctx context.Context, db bun.IDB) error {
		if _, err := Open(ctx, db, []string{"o/r"}); err == nil {
			t.Error("Open: no error")
		}
		if _, _, err := One(ctx, db, "o/r", 1); err == nil {
			t.Error("One: no error")
		}
		_, err := These(ctx, db, []response.GitHubPullRequest{broken})
		if err == nil {
			t.Error("These: no error")
		}
		return nil
	})
}

// odd would end a statement that took it as its own text, and start another.
const odd = `'?0 ?'); drop table pull_requests; --`

// TestOddValues checks that pull requests of repositories whose names have
// quotes, ?, --, ; and other cases are kept and found whole, and that a NUL
// byte in a repository's name is refused, not cut off.
func TestOddValues(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	var kept []response.GitHubPullRequest
	for _, name := range []string{"o/r" + odd, "o/s"} {
		p := response.GitHubPullRequest{
			ID: name, Number: 1, Title: odd + "\x00 after",
		}
		p.Repository.NameWithOwner = name
		kept = append(kept, p)
	}
	seen := map[string]string{odd + "\x00": odd + "\x00"}
	branches := map[string]mainbranch.Summary{"o/r" + odd: {SHA: odd + "\x00"}}
	writes, err := Keep(kept, nil, time.Now(), seen, branches)
	if err == nil {
		err = s.KeepPoll(ctx, store.GitHub, store.Poll{}, writes...)
	}
	if err != nil {
		t.Fatal(err)
	}
	upper := strings.ToUpper("o/r" + odd)
	cut := kept[0]
	cut.Repository.NameWithOwner += "\x00"
	read(t, s, func(ctx context.Context, db bun.IDB) error {
		open, err := Open(ctx, db, []string{upper, "o/s"})
		one, found, oneErr := One(ctx, db, "o/r"+odd, 1)
		these, theseErr := These(ctx, db, kept)
		if err = errors.Join(err, oneErr, theseErr); err != nil ||
			len(open) != 2 || !found || one.Title != odd+"\x00 after" ||
			len(these) != 2 {
			t.Error(open, one, found, these, err)
		}
		_, openNUL := Open(ctx, db, []string{"o/r" + odd + "\x00"})
		_, _, oneNUL := One(ctx, db, "o/r"+odd+"\x00", 1)
		_, theseNUL := These(ctx, db, []response.GitHubPullRequest{cut})
		if openNUL == nil || oneNUL == nil || theseNUL == nil {
			t.Error("a NUL went through:", openNUL, oneNUL, theseNUL)
		}
		gotSeen, seenErr := Seen(ctx, db)
		gotBranches, branchesErr := MainBranches(ctx, db)
		if seenErr != nil || branchesErr != nil || !maps.Equal(gotSeen, seen) ||
			!maps.EqualFunc(gotBranches, branches, sameSHA) {
			t.Error("seen and main:", gotSeen, gotBranches, seenErr, branchesErr)
		}
		return nil
	})
	writes, err = Keep(
		[]response.GitHubPullRequest{cut}, nil, time.Now(), nil, nil,
	)
	if err != nil ||
		s.KeepPoll(ctx, store.GitHub, store.Poll{}, writes...) == nil {
		t.Error("a NUL was kept:", err)
	}
}

// sameSHA says whether a and b name one commit.
func sameSHA(a, b mainbranch.Summary) bool { return a.SHA == b.SHA }
