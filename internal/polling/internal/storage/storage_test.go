package storage

import (
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

// TestReadLists checks that each followed project and repository is listed
// once, whatever the case of a repository, beside all that is followed.
func TestReadLists(t *testing.T) {
	s, _ := opened(t, `insert into following values
		('o/r', 'q', 'two'), ('a/b', 'p', 'one'), ('O/R', 'p', 'one')`)
	kept, err := Read(t.Context(), s)
	if err != nil || len(kept.Following) != 3 ||
		!slices.Equal(kept.Projects, []string{"p", "q"}) ||
		len(kept.Repositories) != 2 || kept.Repositories[0] != "a/b" ||
		!strings.EqualFold(kept.Repositories[1], "o/r") {
		t.Error(kept, err)
	}
}

// TestKeepOnlyItsRow checks that a kept record reads back as the record of
// its own service, and that keeping it changes no row of the GitHub part's,
// such as what was seen and the main branches.
func TestKeepOnlyItsRow(t *testing.T) {
	const branches = `{"o/r":{"sha":"aaaa"}}`
	s, home := opened(t,
		`insert into github_polls values ('seen', '{"a":"b"}')`,
		`insert into github_polls values ('main_branches', '`+branches+`')`)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	err := Keep(t.Context(), s, Linear, Poll{Failure: "no", Answered: at})
	if err == nil {
		err = Keep(t.Context(), s, GitHub, Poll{Answered: at.Add(time.Hour)})
	}
	kept, readErr := Read(t.Context(), s)
	if err != nil || readErr != nil || kept.Linear.Failure != "no" ||
		!kept.Linear.Answered.Equal(at) ||
		!kept.GitHub.Answered.Equal(at.Add(time.Hour)) {
		t.Error(kept, err, readErr)
	}
	rows, err := database(t, home).QueryContext(t.Context(),
		`select name || '=' || value from github_polls order by name`)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for rows.Next() {
		var row string
		if err := rows.Scan(&row); err != nil {
			t.Fatal(err)
		}
		all = append(all, row)
	}
	if want := []string{
		"main_branches=" + branches, `seen={"a":"b"}`,
	}; rows.Err() != nil || !slices.Equal(all, want) {
		t.Error(all, rows.Err())
	}
}

// TestReadFails checks that a database that cannot be read fails Read.
func TestReadFails(t *testing.T) {
	s, _ := opened(t, `drop table state`)
	if _, err := Read(t.Context(), s); err == nil {
		t.Error("read without a table state")
	}
}
