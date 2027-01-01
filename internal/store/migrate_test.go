package store

import (
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/sqlitedialect"
	"github.com/uptrace/bun/migrate"
)

// listSchema is the database as the list of open issues made it, before zk had
// migrations, with something in each table.
const listSchema = `
create table following (
	repository text collate nocase,
	project text,
	name text not null,
	primary key (repository, project)
) strict;
create table issues (
	id text primary key check (id <> ''),
	identifier text not null collate nocase,
	project text not null,
	closed text not null,
	issue text not null
) strict;
create table state (
	name text primary key,
	value text not null
) strict;
insert into following values ('o/r', 'p', 'one');
insert into issues values ('a', 'SPA-1', 'p', '', '{"title":"Kept"}');
insert into state values ('linear', '{"answered":"2026-12-25T10:00:00Z"}')`

// databaseFile returns the path of zk's database below home, and makes its
// folder.
func databaseFile(t *testing.T, home string) string {
	t.Helper()
	dir := filepath.Join(home, "Library", "Application Support", "zk")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "zk.db")
}

// raw opens the file at path past the store, and closes it after the test.
func raw(t *testing.T, path string, statements ...string) *bun.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	for _, statement := range statements {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	return bun.NewDB(db, sqlitedialect.New())
}

// column returns the texts that query gives.
func column(t *testing.T, db *bun.DB, query string) []string {
	t.Helper()
	var texts []string
	rows, err := db.DB.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			t.Fatal(err)
		}
		texts = append(texts, text)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return texts
}

// data is everything that listSchema put in the tables.
const data = `select repository || project || name from following
union all select id || identifier || issue from issues
union all select name || value from state`

// bunTables are the names of bun's tables that a database holds.
const bunTables = `select name from sqlite_schema where name like 'bun%'`

// checkKept checks that the data of listSchema is still in s, and reads well,
// with what zk follows and the record of a poll, which follow and poll
// keep, as they were written.
func checkKept(t *testing.T, s Store) {
	t.Helper()
	view, err := readView(t.Context(), s)
	poll := stateValue(t, s.db, "linear")
	followed := column(t, s.db, `select repository || project || name from following`)
	if err != nil || !slices.Equal(followed, []string{"o/rpone"}) ||
		len(view.Issues) != 1 ||
		view.Issues[0].Title != "Kept" ||
		poll != `{"answered":"2026-12-25T10:00:00Z"}` {
		t.Error("after the migrations:", view, poll, err)
	}
}

// stateValue returns the text of the row name of the table state in db.
func stateValue(t *testing.T, db *bun.DB, name string) string {
	t.Helper()
	values := column(t, db, `select value from state where name = '`+name+`'`)
	if len(values) != 1 {
		t.Fatal("rows of", name, values)
	}
	return values[0]
}

// copies returns the names of the files beside the database but itself.
func copies(t *testing.T, path string) []string {
	t.Helper()
	files, err := filepath.Glob(path + ".*")
	if err != nil {
		t.Fatal(err)
	}
	for i := range files {
		files[i] = strings.TrimPrefix(files[i], path+".")
	}
	return files
}

// TestMigrateList checks that a database of the list of open issues is
// migrated with its data, after a copy of it that only the user can read, and
// that a second Open migrates and copies nothing.
func TestMigrateList(t *testing.T) {
	home := t.TempDir()
	path := databaseFile(t, home)
	before := column(t, raw(t, path, listSchema), data)
	s := opened(t, home)
	checkKept(t, s)
	want := []string{"before-20261226000001_issues"}
	if got := copies(t, path); !slices.Equal(got, want) {
		t.Fatal("copies:", got)
	}
	copied := path + "." + want[0]
	info, err := os.Stat(copied)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Error("the copy:", info.Mode(), err)
	}
	if got := column(t, raw(t, copied), data); !slices.Equal(got, before) {
		t.Error("the copy holds", got, "want", before)
	}
	if got := column(t, raw(t, copied), bunTables); len(got) != 0 {
		t.Error("the copy got", got)
	}
	ran := column(t, raw(t, path), `select name from bun_migrations`)
	if err := os.Remove(copied); err != nil {
		t.Fatal(err)
	}
	opened(t, home)
	again := column(t, raw(t, path), `select name from bun_migrations`)
	if !slices.Equal(ran, again) || len(copies(t, path)) != 0 {
		t.Error("the second Open:", ran, again, copies(t, path))
	}
}

// TestMigrateChanges checks that a database from before the changes gets their
// table and index, after a copy of it without them, and keeps its data.
func TestMigrateChanges(t *testing.T) {
	home := t.TempDir()
	path := databaseFile(t, home)
	s := opened(t, home)
	const made = `select name from sqlite_schema where name like 'changes%'
		order by name`
	// As the background service's zk leaves it, with something in it.
	db := raw(t, path, `drop table changes`,
		`delete from bun_migrations where name = '20261226000003'`,
		`insert into state values ('linear', '{"failure":"kept"}')`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	opened(t, home) // runs the migration
	copied := "before-20261226000003_changes"
	if got := copies(t, path); !slices.Equal(got, []string{copied}) {
		t.Fatal("copies:", got)
	}
	if got := column(t, raw(t, path+"."+copied), made); len(got) != 0 {
		t.Error("the copy got", got)
	}
	want := []string{"changes", "changes_item"}
	poll := stateValue(t, db, "linear")
	if got := column(t, db, made); !slices.Equal(got, want) ||
		poll != `{"failure":"kept"}` {
		t.Error("after the migration:", got, poll)
	}
}

// TestMigrateRuns checks that a database from before runs gets the runs table
// and its two indexes, after a sibling backup without them, keeping its data.
func TestMigrateRuns(t *testing.T) {
	home := t.TempDir()
	path := databaseFile(t, home)
	s := opened(t, home)
	const made = `select name from sqlite_schema where name like 'runs%'
		order by name`
	db := raw(t, path, `drop table runs`,
		`delete from bun_migrations where name = '20261227000001'`,
		`insert into state values ('github', '{"failure":"kept"}')`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	opened(t, home) // runs the migration
	copied := "before-20261227000001_runs"
	if got := copies(t, path); !slices.Equal(got, []string{copied}) {
		t.Fatal("copies:", got)
	}
	if got := column(t, raw(t, path+"."+copied), made); len(got) != 0 {
		t.Error("the copy got", got)
	}
	want := []string{"runs", "runs_pull_request", "runs_running"}
	poll := stateValue(t, db, "github")
	if got := column(t, db, made); !slices.Equal(got, want) ||
		poll != `{"failure":"kept"}` {
		t.Error("after the migration:", got, poll)
	}
}

// TestMigrateGitHubPolls checks that a database of main at 8f9245f, whose
// GitHub poll row holds seen and main, gets the empty table github_polls,
// with a copy taken first, and keeps its poll row.
func TestMigrateGitHubPolls(t *testing.T) {
	home := t.TempDir()
	path := databaseFile(t, home)
	s := opened(t, home)
	const made = `select name from sqlite_schema where name like 'github_polls%'`
	db := raw(t, path, `drop table if exists github_polls`,
		`delete from bun_migrations where name = '20261228000001'`,
		`insert into state values ('github', '{"failure":"kept",`+
			`"seen":{"P1":"m"},"main":{"o/r":{"sha":"abc"}}}')`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	opened(t, home) // runs the migration
	copied := "before-20261228000001_github_polls"
	if got := copies(t, path); !slices.Equal(got, []string{copied}) {
		t.Fatal("copies:", got)
	}
	if got := column(t, raw(t, path+"."+copied), made); len(got) != 0 {
		t.Error("the copy got", got)
	}
	rows := column(t, db, `select name from github_polls`)
	poll := stateValue(t, db, "github")
	if got := column(t, db, made); !slices.Equal(got, []string{"github_polls"}) ||
		len(rows) != 0 || !strings.HasPrefix(poll, `{"failure":"kept",`) {
		t.Error("after the migration:", got, rows, poll)
	}
}

// TestMigrateIssuesDomainFormat checks that legacy valid JSON rows convert to
// format 1 after taking a mode-0600 backup, already-converted and non-JSON
// rows stay untouched, and the trigger blocks legacy valid JSON writes.
func TestMigrateIssuesDomainFormat(t *testing.T) {
	home := t.TempDir()
	path := databaseFile(t, home)
	s := opened(t, home)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db := raw(t, path,
		`drop trigger issues_require_domain_format`,
		`delete from bun_migrations where name = '20261231000001'`,
		`insert into issues values ('legacy', 'SPA-1', 'p', '', '{"title":"Old"}')`,
		`insert into issues values ('kept', 'SPA-2', 'p', '', '{"format":1,"id":"kept","title":"New"}')`,
		`insert into issues values ('bad', 'SPA-3', 'p', '', 'no JSON')`,
	)
	opened(t, home)
	copied := "before-20261231000001_issues_domain_format"
	if got := copies(t, path); !slices.Equal(got, []string{copied}) {
		t.Fatal("copies:", got)
	}
	info, err := os.Stat(path + "." + copied)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Error("backup mode:", info.Mode(), err)
	}
	legacy := column(t, db,
		`select json_extract(issue, '$.format') || '|' || json_extract(issue, '$.id') from issues where id = 'legacy'`)
	kept := column(t, db, `select issue from issues where id = 'kept'`)
	bad := column(t, db, `select issue from issues where id = 'bad'`)
	if !slices.Equal(legacy, []string{"1|legacy"}) ||
		!slices.Equal(kept, []string{`{"format":1,"id":"kept","title":"New"}`}) ||
		!slices.Equal(bad, []string{"no JSON"}) {
		t.Errorf("rows: legacy=%v kept=%v bad=%v", legacy, kept, bad)
	}
	if _, err := db.DB.ExecContext(t.Context(),
		`insert into issues values ('x', 'SPA-9', 'p', '', '{"id":"x"}')`,
	); err == nil {
		t.Error("trigger allowed legacy valid JSON insert")
	}
	if _, err := db.DB.ExecContext(t.Context(),
		`insert into issues values ('bad2', 'SPA-10', 'p', '', 'not JSON')`,
	); err != nil {
		t.Errorf("trigger blocked corrupt non-JSON insert: %v", err)
	}
}

// TestMigrateForgeStorage checks that upgrading replaces github_polls with
// forge_polls, clears cached pull_requests after a 0600 backup, and advances
// followedSince timestamps on state row 'github' to answered.
func TestMigrateForgeStorage(t *testing.T) {
	home := t.TempDir()
	path := databaseFile(t, home)
	s := opened(t, home)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db := raw(t, path,
		`drop table forge_polls`,
		`delete from bun_migrations where name = '20270101000001'`,
		`create table github_polls (name text primary key, value text not null) strict`,
		`insert into github_polls values ('seen', '{"P1":"m1"}')`,
		`insert into pull_requests values ('o/r', 1, '', '{"id":"P1"}')`,
		`insert into state values ('github', '{"answered":"2026-12-30T10:00:00Z",`+
			`"followedSince":{"o/r":"2026-12-20T00:00:00Z","o/s":"2026-12-25T00:00:00Z"}}')`,
	)
	opened(t, home)
	copied := "before-20270101000001_forge_storage"
	if got := copies(t, path); !slices.Equal(got, []string{copied}) {
		t.Fatal("copies:", got)
	}
	info, err := os.Stat(path + "." + copied)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Error("backup mode:", info.Mode(), err)
	}
	tables := column(t, db,
		`select name from sqlite_schema where name in ('forge_polls', 'github_polls')`)
	pulls := column(t, db, `select count(*) from pull_requests`)
	poll := stateValue(t, db, "github")
	wantPoll := `{"answered":"2026-12-30T10:00:00Z","followedSince":` +
		`{"o/r":"2026-12-30T10:00:00Z","o/s":"2026-12-30T10:00:00Z"}}`
	if !slices.Equal(tables, []string{"forge_polls"}) ||
		!slices.Equal(pulls, []string{"0"}) || poll != wantPoll {
		t.Errorf("after migration: tables=%v pulls=%v poll=%s", tables, pulls, poll)
	}

	// Zero answered, null followedSince, and unreadable JSON leave state untouched.
	for name, row := range map[string]string{
		"zero answered":   `{"answered":"0001-01-01T00:00:00Z","followedSince":{"o/r":"2026-12-20T00:00:00Z"}}`,
		"null map":        `{"answered":"2026-12-30T10:00:00Z","followedSince":null}`,
		"unreadable json": `not json`,
	} {
		h := t.TempDir()
		p := databaseFile(t, h)
		ss := opened(t, h)
		if err := ss.Close(); err != nil {
			t.Fatal(err)
		}
		ddb := raw(t, p,
			`drop table forge_polls`,
			`delete from bun_migrations where name = '20270101000001'`,
			`insert into state values ('github', '`+row+`')`,
		)
		opened(t, h)
		if got := stateValue(t, ddb, "github"); got != row {
			t.Errorf("%s: got %s, want %s", name, got, row)
		}
	}
}

// TestNewerRefused checks that a database that records a migration that zk
// does not know is refused with a message to update zk, and that nothing is
// written: only the mode of a file that others could read is set.
func TestNewerRefused(t *testing.T) {
	home := t.TempDir()
	path := databaseFile(t, home)
	opened(t, home)
	raw(t, path, `insert into bun_migrations (name, group_id)
		values ('99991231000000', 9)`)
	wider(t, path)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = openAt(t.Context(), home)
	if err == nil || !strings.Contains(err.Error(), "99991231000000") ||
		!strings.HasSuffix(err.Error(), "update zk") ||
		!strings.Contains(err.Error(), path) {
		t.Error("Open:", err)
	}
	after, readErr := os.ReadFile(path)
	info, statErr := os.Stat(path)
	if readErr != nil || statErr != nil || !slices.Equal(before, after) ||
		info.Mode().Perm() != 0o600 || len(copies(t, path)) != 0 {
		t.Error("something was written:", info.Mode(), copies(t, path))
	}
}

// TestOpenAtOnce checks that several zk that open a database at once all get
// it, whether it is new or there already, and that each migration ran once.
func TestOpenAtOnce(t *testing.T) {
	for _, schema := range []string{listSchema, ""} {
		home := t.TempDir()
		path := databaseFile(t, home)
		if schema != "" {
			raw(t, path, schema)
		}
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				s, err := openAt(t.Context(), home)
				if err != nil {
					t.Error(err)
					return
				}
				if err := s.Close(); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		ran := column(t, raw(t, path),
			`select name from bun_migrations order by name`)
		if len(ran) == 0 || len(slices.Compact(slices.Clone(ran))) != len(ran) {
			t.Error("ran:", ran)
		}
	}
}

// TestOpenTurnsOnWAL checks that a database as the list of pull requests made
// it, with every migration run and not in WAL mode, is in WAL mode after the
// next Open, and that the one after that takes no lock.
func TestOpenTurnsOnWAL(t *testing.T) {
	home := t.TempDir()
	path := databaseFile(t, home)
	open := func() {
		t.Helper()
		s, err := openAt(t.Context(), home)
		if err == nil {
			err = s.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	mode := func(statement string) []string {
		t.Helper()
		return column(t, raw(t, path), statement)
	}
	open()
	before := mode("pragma journal_mode = delete")
	open()
	after := mode("pragma journal_mode")
	if !slices.Equal(before, []string{"delete"}) ||
		!slices.Equal(after, []string{"wal"}) || len(copies(t, path)) != 0 {
		t.Error(before, after, copies(t, path))
	}
	lock := filepath.Join(filepath.Dir(path), lockFile)
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	open()
	if _, err := os.Stat(lock); !errors.Is(err, fs.ErrNotExist) {
		t.Error("an Open with nothing to do took the lock:", err)
	}
}

// TestRanMeanwhile checks that nothing is copied or run when another zk ran
// the migrations while this one waited for bun's lock.
func TestRanMeanwhile(t *testing.T) {
	home := t.TempDir()
	s := opened(t, home)
	known := migrate.NewMigrations()
	if err := known.Discover(files); err != nil {
		t.Fatal(err)
	}
	err := s.run(t.Context(), known)
	if err != nil || len(copies(t, databaseFile(t, home))) != 0 {
		t.Error("run:", err, copies(t, databaseFile(t, home)))
	}
}

// TestCopyFails checks that nothing is migrated when the database cannot be
// copied, that the lock is released, and that an older copy is replaced.
func TestCopyFails(t *testing.T) {
	const copied = ".before-20261226000001_issues"
	for _, blocked := range []string{copied + ".part", copied} {
		home := t.TempDir()
		path := databaseFile(t, home)
		db := raw(t, path, listSchema)
		// A folder that is not empty, where a file is to be written.
		inside := filepath.Join(path+blocked, "inside")
		if err := os.MkdirAll(inside, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := openAt(t.Context(), home); err == nil {
			t.Fatal("Open worked with", blocked)
		}
		if got := column(t, db, bunTables); len(got) != 0 {
			t.Error("the database got", got)
		}
		if err := os.RemoveAll(path + blocked); err != nil {
			t.Fatal(err)
		}
		older := []byte("an older copy")
		if err := os.WriteFile(path+copied, older, 0o600); err != nil {
			t.Fatal(err)
		}
		checkKept(t, opened(t, home))
		if got := column(t, raw(t, path+copied), data); len(got) != 3 {
			t.Error("the copy:", got)
		}
		_, err := os.Stat(path + copied + ".part")
		if !errors.Is(err, fs.ErrNotExist) {
			t.Error("the part:", err)
		}
	}
}
