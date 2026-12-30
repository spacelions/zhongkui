package storage

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/following"
	"github.com/spacelions/zhongkui/internal/sharedkernel"
	"github.com/spacelions/zhongkui/internal/store"
)

// opened returns the store in a home of its own after these statements,
// made on its database past the store, and the home.
func opened(t *testing.T, statements ...string) (store.Store, string) {
	t.Helper()
	home := t.TempDir()
	s := store.New(home)
	if err := s.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for _, statement := range statements {
		if _, err := database(t, home).ExecContext(t.Context(),
			statement); err != nil {
			t.Fatal(err)
		}
	}
	return s, home
}

// database returns the database in home, past the store, closed when the
// test ends.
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

func mustFollowed(t *testing.T, repo, project, name string) following.Followed {
	t.Helper()
	entry, err := following.NewFollowed(repo, project, name)
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

func assertBadRepo(t *testing.T, err error, raw string) {
	t.Helper()
	if !errors.Is(err, sharedkernel.ErrRepository) {
		t.Fatalf("err = %v, want sharedkernel.ErrRepository", err)
	}
	if !strings.Contains(err.Error(), strconv.Quote(raw)) {
		t.Errorf("err = %q, want quoted %q", err.Error(), strconv.Quote(raw))
	}
	if strings.ContainsAny(err.Error(), "\n\x1b") {
		t.Errorf("err = %q contains raw newline or escape", err.Error())
	}
}

// TestRowsOfMain checks that rows written the way main at 9379c6d writes
// them, several repositories with several projects, are read in the order
// of the repositories, then of the projects' names, and that nothing
// followed is no list at all.
func TestRowsOfMain(t *testing.T) {
	s, _ := opened(t)
	adapter := New(s)
	if got, err := adapter.Now(t.Context()); got != nil || err != nil {
		t.Error("nothing followed:", got, err)
	}
	s, _ = opened(t, `insert into following values
		('o/s', 'q', 'two'), ('o/r', 'q', 'two'), ('a/b', 'p', 'one'),
		('o/r', 'p', 'one')`)
	got, err := New(s).Now(t.Context())
	want := following.Following{
		mustFollowed(t, "a/b", "p", "one"),
		mustFollowed(t, "o/r", "p", "one"),
		mustFollowed(t, "o/r", "q", "two"),
		mustFollowed(t, "o/s", "q", "two"),
	}
	if err != nil || !slices.Equal(got, want) {
		t.Error(got, err)
	}
}

// TestFollowReplaces checks that following a repository replaces the
// projects that it was followed with, whatever its case, and leaves the
// other repositories; and that unfollowing it, whatever its case, ends it.
func TestFollowReplaces(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t)
	adapter := New(s)
	err := adapter.Follow(ctx, "a/b", []following.Project{{ID: "p", Name: "one"}})
	if err == nil {
		err = adapter.Follow(ctx, "o/r", []following.Project{
			{ID: "p", Name: "one"},
			{ID: "q", Name: "two"},
		})
	}
	if err == nil {
		err = adapter.Follow(ctx, "O/R", []following.Project{{ID: "r", Name: "three"}})
	}
	got, readErr := adapter.Now(ctx)
	want := following.Following{
		mustFollowed(t, "a/b", "p", "one"),
		mustFollowed(t, "O/R", "r", "three"),
	}
	if err != nil || readErr != nil || !slices.Equal(got, want) {
		t.Error("followed:", got, err, readErr)
	}
	err = adapter.Unfollow(ctx, "o/r")
	got, readErr = adapter.Now(ctx)
	if err != nil || readErr != nil ||
		!slices.Equal(got, following.Following{mustFollowed(t, "a/b", "p", "one")}) {
		t.Error("unfollowed:", got, err, readErr)
	}
}

// TestFollowAllOrNothing checks that a follow that fails halfway, here on a
// project named twice, leaves what was followed as it was.
func TestFollowAllOrNothing(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t, `insert into following values ('o/r', 'p', 'one')`)
	adapter := New(s)
	twice := following.Project{ID: "q", Name: "two"}
	if err := adapter.Follow(ctx, "o/r", []following.Project{twice, twice}); err == nil {
		t.Error("followed a project twice")
	}
	got, err := adapter.Now(ctx)
	want := following.Following{mustFollowed(t, "o/r", "p", "one")}
	if err != nil || !slices.Equal(got, want) {
		t.Error(got, err)
	}
}

// TestReadFails checks that a database that cannot be read fails Now returning
// nil, and that a write with a canceled context fails.
func TestReadFails(t *testing.T) {
	s, _ := opened(t, `drop table following`)
	adapter := New(s)
	if got, err := adapter.Now(t.Context()); got != nil || err == nil {
		t.Error("read without a table following:", got, err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := adapter.Unfollow(canceled, "o/r"); err == nil {
		t.Error("unfollowed with a canceled context")
	}
}

// TestOddValues checks that project IDs and names with quotes, ?, --, and ;
// are kept in what zk follows and found whole under a valid repository.
func TestOddValues(t *testing.T) {
	const odd = `'?0 ?'); drop table issues; --`
	s, _ := opened(t)
	adapter := New(s)
	project := "p" + odd
	if err := adapter.Follow(t.Context(), "o/r",
		[]following.Project{{ID: project, Name: odd}}); err != nil {
		t.Fatal(err)
	}
	got, err := adapter.Now(t.Context())
	want := following.Following{mustFollowed(t, "o/r", project, odd)}
	if err != nil || !slices.Equal(got, want) {
		t.Error("read:", got, err)
	}
}

// TestMalformedRepositoryRefused checks that Now fails closed without partial
// rows when storage holds a malformed repository name, and that Follow and
// Unfollow reject malformed repository names before writing.
func TestMalformedRepositoryRefused(t *testing.T) {
	ctx := t.Context()
	badRepos := []string{"bad name", "", "o/r\nforged\x1b[2J"}
	for _, bad := range badRepos {
		s, home := opened(t, `insert into following values ('o/r', 'p', 'one')`)
		if _, err := database(t, home).ExecContext(ctx,
			`insert into following values (?, 'p2', 'broken')`, bad); err != nil {
			t.Fatal(err)
		}
		got, err := New(s).Now(ctx)
		if got != nil || err == nil {
			t.Fatalf("Now with %q = (%v, %v), want (nil, error)", bad, got, err)
		}
		assertBadRepo(t, err, bad)
	}
	s, _ := opened(t, `insert into following values ('o/r', 'p', 'one')`)
	adapter := New(s)
	for _, bad := range badRepos {
		err := adapter.Follow(ctx, bad, []following.Project{{ID: "q", Name: "two"}})
		if err == nil {
			t.Fatalf("Follow(%q) succeeded", bad)
		}
		assertBadRepo(t, err, bad)
		if err := adapter.Unfollow(ctx, bad); err == nil {
			t.Fatalf("Unfollow(%q) succeeded", bad)
		} else {
			assertBadRepo(t, err, bad)
		}
	}
	got, err := adapter.Now(ctx)
	want := following.Following{mustFollowed(t, "o/r", "p", "one")}
	if err != nil || !slices.Equal(got, want) {
		t.Error("existing row changed:", got, err)
	}
}
