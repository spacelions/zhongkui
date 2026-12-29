package storage

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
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
	err := Keep(t.Context(), s, Linear, Poll{Failure: "no", Responded: at})
	if err == nil {
		err = Keep(t.Context(), s, GitHub, Poll{Responded: at.Add(time.Hour)})
	}
	kept, readErr := Read(t.Context(), s)
	if err != nil || readErr != nil || kept.Linear.Failure != "no" ||
		!kept.Linear.Responded.Equal(at) ||
		!kept.GitHub.Responded.Equal(at.Add(time.Hour)) {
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

// TestRecordComesBack checks that each record is read again whole, beside
// what zk follows and when the background service started.
func TestRecordComesBack(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t, `insert into following values ('o/r', 'p', 'one')`)
	started := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	following := []Followed{{Repository: "o/r", Project: "p", Name: "one"}}
	lin := Poll{
		Service: started, Following: following, Asked: started,
		Responded: started, Failure: "no", Redirected: true, Until: started,
	}
	hub := Poll{
		Service: started, FollowedSince: map[string]time.Time{"o/r": started},
	}
	err := s.Started(ctx, store.Service{PID: 7, Started: started})
	if err == nil {
		err = Keep(ctx, s, Linear, lin)
	}
	if err == nil {
		err = Keep(ctx, s, GitHub, hub)
	}
	got, readErr := Read(ctx, s)
	want := Kept{
		Following: following, Projects: []string{"p"},
		Repositories: []string{"o/r"}, Started: started, Linear: lin,
		GitHub: hub,
	}
	if err != nil || readErr != nil || !reflect.DeepEqual(got, want) {
		t.Error(got, err, readErr)
	}
}

// TestPollRowOfMain checks that a GitHub poll row that main at aeaddc1
// wrote, with the keys seen and main that the GitHub part keeps elsewhere
// now, is read without them, and written again.
func TestPollRowOfMain(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t, `insert into state values ('github',
		'{"service":"2026-01-02T03:04:05Z","following":null,`+
		`"asked":"2026-01-02T03:04:05Z","answered":"2026-01-02T03:04:05Z",`+
		`"failure":"","until":"0001-01-01T00:00:00Z",`+
		`"seen":{"PR_1":"m1"},"main":{"o/r":{"sha":"abc"}}}')`)
	responded := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	got, err := Read(ctx, s)
	if err != nil || !got.GitHub.Responded.Equal(responded) {
		t.Fatal(got.GitHub, err)
	}
	if err := Keep(ctx, s, GitHub, Poll{Failure: "down"}); err != nil {
		t.Fatal(err)
	}
	if got, err := Read(ctx, s); err != nil || got.GitHub.Failure != "down" {
		t.Error(got.GitHub, err)
	}
}

// TestRowsOfAnEarlierZK checks that the rows that zk wrote before it had a
// service are read, and name no service; a record that is not kept is zero.
func TestRowsOfAnEarlierZK(t *testing.T) {
	s, _ := opened(t, `insert into state values
		('linear', '{"answered":"2026-01-02T03:04:05Z"}')`)
	got, err := Read(t.Context(), s)
	want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err != nil || !got.Linear.Responded.Equal(want) ||
		!got.Linear.Service.IsZero() || !got.GitHub.Responded.IsZero() ||
		!got.Started.IsZero() {
		t.Error(got, err)
	}
}

// TestBrokenRecord checks that a record that cannot be decoded is an error,
// and that a row of the table state that is not a record is not read.
func TestBrokenRecord(t *testing.T) {
	for _, name := range []string{Linear, GitHub} {
		s, _ := opened(t, `insert into state values ('`+name+`', 'not JSON')`)
		if _, err := Read(t.Context(), s); err == nil ||
			!strings.Contains(err.Error(), "a stored JSON text") {
			t.Error("read a broken record", name, err)
		}
	}
	s, _ := opened(t, `insert into state values ('future', 'not JSON')`)
	if _, err := Read(t.Context(), s); err != nil {
		t.Error("read a row that is no record:", err)
	}
}

// TestKeepFails checks that a record that cannot be written is an error.
func TestKeepFails(t *testing.T) {
	s, _ := opened(t, `create trigger refuse before insert on state
		begin select raise(abort, 'no'); end`)
	if err := Keep(t.Context(), s, GitHub, Poll{}); err == nil {
		t.Error("kept a refused record")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Keep(canceled, s, GitHub, Poll{}); err == nil {
		t.Error("kept with a canceled context")
	}
}

// TestOddValues checks that values with quotes, ?, --, ; and a NUL byte are
// kept in a record, and found whole.
func TestOddValues(t *testing.T) {
	const odd = `'?0 ?'); drop table issues; --`
	s, _ := opened(t)
	following := []Followed{{Repository: "o/r" + odd, Project: "p" + odd, Name: odd}}
	err := Keep(t.Context(), s, Linear,
		Poll{Following: following, Failure: odd + "\x00"})
	got, readErr := Read(t.Context(), s)
	if err != nil || readErr != nil ||
		!slices.Equal(got.Linear.Following, following) ||
		got.Linear.Failure != odd+"\x00" {
		t.Error(got.Linear, err, readErr)
	}
}
