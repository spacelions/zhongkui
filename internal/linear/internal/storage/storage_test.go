package storage

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/linear/internal/client"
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

// kept keeps these issues and changes with s, as a poll that began at asked.
func kept(
	t *testing.T, s store.Store, issues []client.Issue,
	changes []client.Change, asked time.Time,
) {
	t.Helper()
	writes, err := Keep(issues, changes, asked)
	if err == nil {
		err = s.KeepPoll(t.Context(), store.Linear, store.Poll{}, writes...)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// made returns an issue of project with this ID and title, finished when
// done.
func made(id, project, title string, done bool) client.Issue {
	i := client.Issue{ID: id, Identifier: "SPA-" + id, Title: title}
	i.Project.ID = project
	if done {
		i.State.Type = "completed"
	}
	return i
}

// titles returns the title of each issue, in order.
func titles(issues []client.Issue) []string {
	all := []string{}
	for _, i := range issues {
		all = append(all, i.Title)
	}
	return all
}

// TestKeepAndRead checks that what Keep returns keeps the issues and the
// changes in one write, and that Open, These, All and Named read them back:
// the open ones of some projects, those with some IDs, open or not, all of
// some projects, and those of some projects with an identifier, whatever its
// case.
func TestKeepAndRead(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	whole := strings.Repeat("a", 201) + "\nb\nc"
	kept(t, s, []client.Issue{
		made("1", "p", "one", false), made("2", "p", "two", true),
		made("3", "q", "three", false),
	}, []client.Change{
		{Item: "1", Kind: "title", Old: whole, New: whole, Who: "Ada"},
		{Item: "1", Kind: "comment", Text: "\n one\n\ntwo\nthree"},
	}, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	read(t, s, func(ctx context.Context, db bun.IDB) error {
		open, openErr := Open(ctx, db, []string{"p"})
		these, theseErr := These(ctx, db, []string{"2", "3", "none"})
		all, allErr := All(ctx, db, []string{"p", "q"})
		named, namedErr := Named(ctx, db, []string{"p"}, "spa-2")
		other, otherErr := Named(ctx, db, []string{"p"}, "SPA-3")
		if err := errors.Join(openErr, theseErr, allErr, namedErr,
			otherErr); err != nil {
			t.Fatal(err)
		}
		for name, c := range map[string]struct{ got, want []string }{
			"Open":                     {titles(open), []string{"one"}},
			"These":                    {titles(these), []string{"two", "three"}},
			"All":                      {titles(all), []string{"one", "two", "three"}},
			"Named":                    {titles(named), []string{"two"}},
			"Named in another project": {titles(other), []string{}},
		} {
			if !slices.Equal(c.got, c.want) {
				t.Errorf("%s: %q, want %q", name, c.got, c.want)
			}
		}
		var rows []string
		err := db.NewSelect().Table("issues").
			ColumnExpr("id || identifier || project || '|' || closed").
			Order("id").Scan(ctx, &rows)
		want := []string{"1SPA-1p|", "2SPA-2p|finished", "3SPA-3q|"}
		if err != nil || !slices.Equal(rows, want) {
			t.Errorf("rows: %q, %v", rows, err)
		}
		// A long text's first lines go into the new value; the old one is
		// kept whole.
		var changes []string
		err = db.NewSelect().Table("changes").
			ColumnExpr("service || item || kind || old_value || '|' || "+
				"new_value || who || noticed").Order("id").Scan(ctx, &changes)
		wantChanges := []string{
			"linear1title" + whole + "|" + whole + "Ada2026-01-02T03:04:05Z",
			"linear1comment|one\ntwo2026-01-02T03:04:05Z",
		}
		if err != nil || !slices.Equal(changes, wantChanges) {
			t.Errorf("changes: %q, %v", changes, err)
		}
		return nil
	})
	// With no ID, These does not ask the database.
	none, err := These(ctx, nil, nil)
	if err != nil || none != nil {
		t.Error("These of none:", none, err)
	}
	// A closed database fails each read that asks it.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	err = s.Read(ctx, func(ctx context.Context, db bun.IDB) error {
		_, err := These(ctx, db, []string{"1"})
		return err
	})
	if err == nil {
		t.Error("read a closed database")
	}
}

// TestSameRowsStay checks that a poll writes an issue's row only when it
// changes it: all open issues come at every poll.
func TestSameRowsStay(t *testing.T) {
	s := opened(t)
	issue := made("a", "p", "one", false)
	keep := func() int {
		t.Helper()
		kept(t, s, []client.Issue{issue}, nil, time.Time{})
		// The count is that of the store's one connection, since it opened.
		var changes int
		read(t, s, func(ctx context.Context, db bun.IDB) error {
			return db.NewRaw("select total_changes()").Scan(ctx, &changes)
		})
		return changes
	}
	before := keep()
	var written []int
	for _, change := range []func(){
		func() {},
		func() { issue.Identifier = "SPA-2" },
		func() { issue.Project.ID = "q" },
		func() { issue.State.Type = "canceled" },
		func() { issue.Title = "two" },
	} {
		change()
		after := keep()
		written = append(written, after-before)
		before = after
	}
	// Each time the poll's own row is written, and the row that changed.
	want := []int{1, 2, 2, 2, 2}
	if !slices.Equal(written, want) {
		t.Error(written)
	}
}

// TestBrokenRows checks that a stored issue that does not decode fails each
// read.
func TestBrokenRows(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	err := s.KeepPoll(ctx, store.Linear, store.Poll{}, store.Does(
		store.Queries().NewRaw(
			`insert into issues values ('b', 'SPA-2', 'p', '', 'no JSON')`,
		),
	))
	if err != nil {
		t.Fatal(err)
	}
	read(t, s, func(ctx context.Context, db bun.IDB) error {
		_, openErr := Open(ctx, db, []string{"p"})
		_, theseErr := These(ctx, db, []string{"b"})
		_, allErr := All(ctx, db, []string{"p"})
		_, namedErr := Named(ctx, db, []string{"p"}, "SPA-2")
		for name, err := range map[string]error{
			"Open": openErr, "These": theseErr, "All": allErr, "Named": namedErr,
		} {
			if err == nil || !strings.Contains(err.Error(), "a stored JSON text") {
				t.Errorf("%s: %v", name, err)
			}
		}
		return nil
	})
}

// odd would end a statement that took it as its own text, and start another.
const odd = `'?0 ?'); drop table issues; --`

// TestOddValues checks that issues whose IDs, projects and texts have quotes,
// ?, --, ; and a NUL byte are kept and found whole, also by those IDs, and
// that a NUL byte in a value that the database finds a row by is refused, not
// cut off.
func TestOddValues(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	project := "p" + odd
	// A NUL travels in an answer, which is JSON text.
	open := made("a"+odd, project, odd+"\x00 after", false)
	open.Identifier = "SPA-1" + odd
	closed := made("b", "q", odd+"\x00 after", true)
	kept(t, s, []client.Issue{open, closed}, nil, time.Now())
	read(t, s, func(ctx context.Context, db bun.IDB) error {
		got, err := Open(ctx, db, []string{project})
		byID, idErr := These(ctx, db, []string{"a" + odd, "b"})
		named, namedErr := Named(ctx, db, []string{project}, "SPA-1"+odd)
		if err = errors.Join(err, idErr, namedErr); err != nil ||
			len(got) != 1 || got[0].ID != "a"+odd ||
			got[0].Title != odd+"\x00 after" || len(byID) != 2 ||
			len(named) != 1 {
			t.Error(got, byID, named, err)
		}
		_, openNUL := Open(ctx, db, []string{project + "\x00"})
		_, idNUL := These(ctx, db, []string{"b\x00"})
		_, namedNUL := Named(ctx, db, []string{project}, "SPA-1\x00")
		if openNUL == nil || idNUL == nil || namedNUL == nil {
			t.Error("a NUL went through:", openNUL, idNUL, namedNUL)
		}
		return nil
	})
	writes, err := Keep([]client.Issue{made("c\x00", "p", "", false)}, nil,
		time.Now())
	if err != nil ||
		s.KeepPoll(ctx, store.Linear, store.Poll{}, writes...) == nil {
		t.Error("a NUL was kept:", err)
	}
	read(t, s, func(ctx context.Context, db bun.IDB) error {
		all, err := All(ctx, db, []string{project, "q", "p"})
		if err != nil || len(all) != 2 {
			t.Error("written:", all, err)
		}
		return nil
	})
}
