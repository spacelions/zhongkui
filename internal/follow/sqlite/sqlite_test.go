package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/sharedkernel"
	"github.com/spacelions/zhongkui/internal/store"
)

func opened(t *testing.T, statements ...string) (store.Store, string) {
	t.Helper()
	home := t.TempDir()
	s := store.New(home)
	if err := s.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	db := database(t, home)
	for _, statement := range statements {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	return s, home
}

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

func mustRepo(t *testing.T, raw string) sharedkernel.Repository {
	t.Helper()
	repo, err := sharedkernel.ParseRepository(raw)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestEmptyAndOrdering(t *testing.T) {
	s, _ := opened(t)
	adapter := New(s)
	if got, err := adapter.Load(t.Context()); got != nil || err != nil {
		t.Errorf("empty table: got %v, %v", got, err)
	}
	s, _ = opened(t, `insert into following values
		('o/s', 'q', 'two'), ('o/r', 'q', 'two'), ('a/b', 'p', 'one'),
		('o/r', 'p', 'one')`)
	got, err := New(s).Load(t.Context())
	want := []follow.Record{
		{Repository: "a/b", Project: "p", Name: "one"},
		{Repository: "o/r", Project: "p", Name: "one"},
		{Repository: "o/r", Project: "q", Name: "two"},
		{Repository: "o/s", Project: "q", Name: "two"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Load() = %v, %v; want %v", got, err, want)
	}
}

func TestReplaceAndDeleteCaseInsensitively(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t)
	adapter := New(s)
	other := mustRepo(t, "a/b")
	lower := mustRepo(t, "o/r")
	upper := mustRepo(t, "O/R")

	if err := adapter.Replace(ctx, other, []follow.Project{
		{ID: "p", Name: "one"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := adapter.Replace(ctx, lower, []follow.Project{
		{ID: "p", Name: "one"},
		{ID: "q", Name: "two"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := adapter.Replace(ctx, upper, []follow.Project{
		{ID: "r", Name: "three"},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := adapter.Load(ctx)
	want := []follow.Record{
		{Repository: "a/b", Project: "p", Name: "one"},
		{Repository: "O/R", Project: "r", Name: "three"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("after replace: %v, %v; want %v", got, err, want)
	}
	if err := adapter.Delete(ctx, lower); err != nil {
		t.Fatal(err)
	}
	got, err = adapter.Load(ctx)
	if err != nil || !slices.Equal(got, want[:1]) {
		t.Errorf("after delete: %v, %v; want %v", got, err, want[:1])
	}
}

func TestReplaceAllOrNothing(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t, `insert into following values ('o/r', 'p', 'one')`)
	adapter := New(s)
	dup := follow.Project{ID: "q", Name: "two"}
	if err := adapter.Replace(ctx, mustRepo(t, "o/r"), []follow.Project{
		dup, dup,
	}); err == nil {
		t.Error("expected duplicate primary-key failure")
	}
	got, err := adapter.Load(ctx)
	want := []follow.Record{{Repository: "o/r", Project: "p", Name: "one"}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("after failed replace: %v, %v; want %v", got, err, want)
	}
}

func TestLoadAndDeleteFail(t *testing.T) {
	s, _ := opened(t, `drop table following`)
	if got, err := New(s).Load(t.Context()); got != nil || err == nil {
		t.Errorf("load without table: %v, %v", got, err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := New(s).Delete(canceled, mustRepo(t, "o/r")); err == nil {
		t.Error("deleted with canceled context")
	}
}

func TestSQLSpecialCharactersInProjectAndName(t *testing.T) {
	const odd = `'?0 ?'); drop table issues; --`
	s, _ := opened(t)
	adapter := New(s)
	repo := mustRepo(t, "o/r")
	project := follow.Project{ID: "p" + odd, Name: odd}
	if err := adapter.Replace(t.Context(), repo, []follow.Project{
		project,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := adapter.Load(t.Context())
	want := []follow.Record{
		{Repository: "o/r", Project: project.ID, Name: project.Name},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Load() = %v, %v; want %v", got, err, want)
	}
}

func TestWatchlistWithSQLiteRefusesMalformedRow(t *testing.T) {
	// The STRICT primary key rejects NULL on insert, so "" covers empty values.
	for _, bad := range []string{
		"",
		"bad name",
		"./..",
		"o /r",
		"o/r\nforged\x1b[2J\x00",
	} {
		t.Run(fmt.Sprintf("%q", bad), func(t *testing.T) {
			s, home := opened(t,
				`insert into following values ('a/b', 'p1', 'ok')`)
			if _, err := database(t, home).ExecContext(t.Context(),
				`insert into following values (?, 'p2', 'bad')`, bad,
			); err != nil {
				t.Fatal(err)
			}
			got, err := follow.New(New(s)).Now(t.Context())
			wantQuoted := fmt.Sprintf("%q", bad)
			if got != nil || err == nil ||
				!errors.Is(err, sharedkernel.ErrRepository) ||
				!strings.Contains(err.Error(), wantQuoted) {
				t.Errorf("Now() = %v, %v; want nil and wrapped error naming %s",
					got, err, wantQuoted)
			}
		})
	}
}
