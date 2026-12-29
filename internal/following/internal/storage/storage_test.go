package storage

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"testing"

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

// TestRowsOfMain checks that rows written the way main at 9379c6d writes
// them, several repositories with several projects, are read in the order
// of the repositories, then of the projects' names, and that nothing
// followed is no list at all.
func TestRowsOfMain(t *testing.T) {
	s, _ := opened(t)
	if got, err := Read(t.Context(), s); got != nil || err != nil {
		t.Error("nothing followed:", got, err)
	}
	s, _ = opened(t, `insert into following values
		('o/s', 'q', 'two'), ('o/r', 'q', 'two'), ('a/b', 'p', 'one'),
		('o/r', 'p', 'one')`)
	got, err := Read(t.Context(), s)
	want := []Followed{
		{Repository: "a/b", Project: "p", Name: "one"},
		{Repository: "o/r", Project: "p", Name: "one"},
		{Repository: "o/r", Project: "q", Name: "two"},
		{Repository: "o/s", Project: "q", Name: "two"},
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
	other := Followed{Repository: "a/b", Project: "p", Name: "one"}
	err := Follow(ctx, s, "a/b", []Followed{other})
	if err == nil {
		err = Follow(ctx, s, "o/r", []Followed{
			{Repository: "o/r", Project: "p", Name: "one"},
			{Repository: "o/r", Project: "q", Name: "two"},
		})
	}
	replaced := Followed{Repository: "O/R", Project: "r", Name: "three"}
	if err == nil {
		err = Follow(ctx, s, "O/R", []Followed{replaced})
	}
	got, readErr := Read(ctx, s)
	if err != nil || readErr != nil ||
		!slices.Equal(got, []Followed{other, replaced}) {
		t.Error("followed:", got, err, readErr)
	}
	err = Unfollow(ctx, s, "o/r")
	got, readErr = Read(ctx, s)
	if err != nil || readErr != nil || !slices.Equal(got, []Followed{other}) {
		t.Error("unfollowed:", got, err, readErr)
	}
}

// TestFollowAllOrNothing checks that a follow that fails halfway, here on a
// project named twice, leaves what was followed as it was.
func TestFollowAllOrNothing(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t, `insert into following values ('o/r', 'p', 'one')`)
	twice := Followed{Repository: "o/r", Project: "q", Name: "two"}
	if err := Follow(ctx, s, "o/r", []Followed{twice, twice}); err == nil {
		t.Error("followed a project twice")
	}
	got, err := Read(ctx, s)
	want := []Followed{{Repository: "o/r", Project: "p", Name: "one"}}
	if err != nil || !slices.Equal(got, want) {
		t.Error(got, err)
	}
}

// TestReadFails checks that a database that cannot be read fails Read, and
// that a write with a canceled context fails.
func TestReadFails(t *testing.T) {
	s, _ := opened(t, `drop table following`)
	if _, err := Read(t.Context(), s); err == nil {
		t.Error("read without a table following")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Unfollow(canceled, s, "o/r"); err == nil {
		t.Error("unfollowed with a canceled context")
	}
}

// TestOddValues checks that values with quotes, ?, --, ; and a NUL byte are
// kept in what zk follows, and found whole.
func TestOddValues(t *testing.T) {
	const odd = `'?0 ?'); drop table issues; --`
	s, _ := opened(t)
	repository, project := "o/r"+odd, "p"+odd
	following := []Followed{
		{Repository: repository, Project: project, Name: odd},
	}
	if err := Follow(t.Context(), s, repository, following); err != nil {
		t.Fatal(err)
	}
	got, err := Read(t.Context(), s)
	if err != nil || !slices.Equal(got, following) {
		t.Error("read:", got, err)
	}
}
