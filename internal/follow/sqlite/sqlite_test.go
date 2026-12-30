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
	repo, err := follow.ParseRepository(raw)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func mustEntry(t *testing.T, repository, project, name string) follow.Entry {
	t.Helper()
	entry, err := follow.NewEntry(repository, project, name)
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

func TestEmptyAndOrdering(t *testing.T) {
	s, _ := opened(t)
	adapter := New(s)
	if got, err := adapter.Now(t.Context()); got != nil || err != nil {
		t.Errorf("empty table: got %v, %v", got, err)
	}
	s, _ = opened(t, `insert into following values
		('o/s', 'q', 'two'), ('o/r', 'q', 'two'), ('a/b', 'p', 'one'),
		('o/r', 'p', 'one')`)
	got, err := New(s).Now(t.Context())
	want := follow.List{
		mustEntry(t, "a/b", "p", "one"),
		mustEntry(t, "o/r", "p", "one"),
		mustEntry(t, "o/r", "q", "two"),
		mustEntry(t, "o/s", "q", "two"),
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Now() = %v, %v; want %v", got, err, want)
	}
}

func TestFollowReplacesAndUnfollowsCaseInsensitively(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t)
	adapter := New(s)
	other := mustRepo(t, "a/b")
	lower := mustRepo(t, "o/r")
	upper := mustRepo(t, "O/R")

	if err := adapter.Follow(ctx, other, []follow.Project{
		{ID: "p", Name: "one"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := adapter.Follow(ctx, lower, []follow.Project{
		{ID: "p", Name: "one"},
		{ID: "q", Name: "two"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := adapter.Follow(ctx, upper, []follow.Project{
		{ID: "r", Name: "three"},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := adapter.Now(ctx)
	want := follow.List{
		mustEntry(t, "a/b", "p", "one"),
		mustEntry(t, "O/R", "r", "three"),
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("after replace: %v, %v; want %v", got, err, want)
	}
	if err := adapter.Unfollow(ctx, lower); err != nil {
		t.Fatal(err)
	}
	got, err = adapter.Now(ctx)
	if err != nil || !slices.Equal(got, want[:1]) {
		t.Errorf("after unfollow: %v, %v; want %v", got, err, want[:1])
	}
}

func TestFollowAllOrNothing(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t, `insert into following values ('o/r', 'p', 'one')`)
	adapter := New(s)
	dup := follow.Project{ID: "q", Name: "two"}
	if err := adapter.Follow(ctx, mustRepo(t, "o/r"), []follow.Project{
		dup, dup,
	}); err == nil {
		t.Error("expected duplicate primary-key failure")
	}
	got, err := adapter.Now(ctx)
	want := follow.List{mustEntry(t, "o/r", "p", "one")}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("after failed replace: %v, %v; want %v", got, err, want)
	}
}

func TestReadFails(t *testing.T) {
	s, _ := opened(t, `drop table following`)
	if got, err := New(s).Now(t.Context()); got != nil || err == nil {
		t.Errorf("read without table: %v, %v", got, err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := New(s).Unfollow(canceled, mustRepo(t, "o/r")); err == nil {
		t.Error("unfollowed with canceled context")
	}
}

func TestSQLSpecialCharactersInProjectAndName(t *testing.T) {
	const odd = `'?0 ?'); drop table issues; --`
	s, _ := opened(t)
	adapter := New(s)
	repo := mustRepo(t, "o/r")
	project := follow.Project{ID: "p" + odd, Name: odd}
	if err := adapter.Follow(t.Context(), repo, []follow.Project{
		project,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := adapter.Now(t.Context())
	want := follow.List{mustEntry(t, "o/r", project.ID, project.Name)}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Now() = %v, %v; want %v", got, err, want)
	}
}

func TestMalformedRepositoryRefused(t *testing.T) {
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
			got, err := New(s).Now(t.Context())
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

func TestZeroValueRepositoryRefused(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t, `insert into following values ('a/b', 'p1', 'ok')`)
	adapter := New(s)
	var zero sharedkernel.Repository
	if err := adapter.Follow(ctx, zero, []follow.Project{
		{ID: "p2", Name: "bad"},
	}); !errors.Is(err, sharedkernel.ErrRepository) ||
		!strings.Contains(err.Error(), `""`) {
		t.Errorf("Follow(zero) = %v", err)
	}
	if err := adapter.Unfollow(ctx, zero); !errors.Is(
		err, sharedkernel.ErrRepository,
	) || !strings.Contains(err.Error(), `""`) {
		t.Errorf("Unfollow(zero) = %v", err)
	}
	got, err := adapter.Now(ctx)
	want := follow.List{mustEntry(t, "a/b", "p1", "ok")}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("rows changed after zero-value refusal: %v, %v", got, err)
	}
}
