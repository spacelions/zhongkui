package storage

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/github/internal/client"
	"github.com/spacelions/zhongkui/internal/store"
)

// opened returns a store in a home of its own.
func opened(t *testing.T) store.Store {
	t.Helper()
	s, err := store.Open(t.Context(), t.TempDir())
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

// TestKeepAndRead checks that what Keep returns keeps the pull requests and
// the changes in one write, that Open, One and These read the pull requests
// back, and that main metadata with a known SHA is kept and read.
func TestKeepAndRead(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	open := client.PullRequest{ID: "P1", Number: 1, State: "OPEN"}
	open.Repository.NameWithOwner = "o/r"
	merged := client.PullRequest{ID: "P2", Number: 2, State: "MERGED"}
	merged.Repository.NameWithOwner = "o/r"
	answers, err := Keep(
		[]client.PullRequest{open, merged},
		[]client.Change{{Item: "P1", Kind: "comment", Text: "hello"}},
		time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	)
	main, mainErr := EncodeMain(map[string]client.RepositoryMain{
		"o/r": {SHA: "abc"}, "o/s": {},
	})
	if err == nil {
		err = errors.Join(mainErr, s.KeepLook(ctx, store.GitHub,
			store.Look{Main: main}, answers...))
	}
	if err != nil {
		t.Fatal(err)
	}
	state, err := store.ReadState(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := Main(state.GitHub, "O/R")
	_, okS, _ := Main(state.GitHub, "o/s")
	if err != nil || !ok || got.SHA != "abc" || okS {
		t.Errorf("main %+v %v %v, o/s %v", got, ok, err, okS)
	}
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
		these, err := These(ctx, db, []client.PullRequest{open, merged})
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

// TestBrokenMain checks that main metadata that does not decode fails.
func TestBrokenMain(t *testing.T) {
	look := store.Look{Main: map[string]json.RawMessage{
		"o/r": json.RawMessage(`"x"`),
	}}
	if _, _, err := Main(look, "o/r"); err == nil {
		t.Error("Main: no error")
	}
}

// TestBrokenRows checks that a stored pull request that does not decode
// fails each read.
func TestBrokenRows(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	row := map[string]any{
		"repository": "o/r", "number": 1, "closed": "", "pull_request": "no JSON",
	}
	err := s.KeepLook(ctx, store.GitHub, store.Look{}, store.Does(
		store.Queries().NewInsert().Model(&row).TableExpr("pull_requests"),
	))
	if err != nil {
		t.Fatal(err)
	}
	broken := client.PullRequest{Number: 1}
	broken.Repository.NameWithOwner = "o/r"
	read(t, s, func(ctx context.Context, db bun.IDB) error {
		if _, err := Open(ctx, db, []string{"o/r"}); err == nil {
			t.Error("Open: no error")
		}
		if _, _, err := One(ctx, db, "o/r", 1); err == nil {
			t.Error("One: no error")
		}
		if _, err := These(ctx, db, []client.PullRequest{broken}); err == nil {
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
	var kept []client.PullRequest
	for _, name := range []string{"o/r" + odd, "o/s"} {
		p := client.PullRequest{ID: name, Number: 1, Title: odd + "\x00 after"}
		p.Repository.NameWithOwner = name
		kept = append(kept, p)
	}
	answers, err := Keep(kept, nil, time.Now())
	if err == nil {
		err = s.KeepLook(ctx, store.GitHub, store.Look{}, answers...)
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
		_, theseNUL := These(ctx, db, []client.PullRequest{cut})
		if openNUL == nil || oneNUL == nil || theseNUL == nil {
			t.Error("a NUL went through:", openNUL, oneNUL, theseNUL)
		}
		return nil
	})
	answers, err = Keep([]client.PullRequest{cut}, nil, time.Now())
	if err != nil ||
		s.KeepLook(ctx, store.GitHub, store.Look{}, answers...) == nil {
		t.Error("a NUL was kept:", err)
	}
}
