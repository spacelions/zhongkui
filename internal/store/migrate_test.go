package store

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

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

// checkKept checks that the data of listSchema is still in s, and reads well.
func checkKept(t *testing.T, s Store) {
	t.Helper()
	view, err := ReadView[answer](t.Context(), s)
	if err != nil || len(view.Following) != 1 || len(view.Issues) != 1 ||
		view.Issues[0].Title != "Kept" || view.Linear.Answered.IsZero() {
		t.Error("after the migrations:", view, err)
	}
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

// TestNewerRefused checks that a database that records a migration that zk
// does not know is refused with a message to update zk, and that neither the
// file nor its mode changes.
func TestNewerRefused(t *testing.T) {
	home := t.TempDir()
	path := databaseFile(t, home)
	opened(t, home)
	raw(t, path, `insert into bun_migrations (name, group_id)
		values ('99991231000000', 9)`)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Open(t.Context(), home)
	if err == nil || !strings.Contains(err.Error(), "99991231000000") ||
		!strings.HasSuffix(err.Error(), "update zk") ||
		!strings.Contains(err.Error(), path) {
		t.Error("Open:", err)
	}
	after, readErr := os.ReadFile(path)
	info, statErr := os.Stat(path)
	if readErr != nil || statErr != nil || !slices.Equal(before, after) ||
		info.Mode().Perm() != 0o644 || len(copies(t, path)) != 0 {
		t.Error("something was written:", info.Mode(), copies(t, path))
	}
}

// TestOpenAtOnce checks that several zk that open a database at once all get
// it, and that each migration ran once.
func TestOpenAtOnce(t *testing.T) {
	for _, schema := range []string{listSchema, "select 1"} {
		home := t.TempDir()
		path := databaseFile(t, home)
		raw(t, path, schema)
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				s, err := Open(t.Context(), home)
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

// TestRanMeanwhile checks that nothing is copied or run when another zk ran
// the migrations while this one waited for bun's lock.
func TestRanMeanwhile(t *testing.T) {
	home := t.TempDir()
	s := opened(t, home)
	known := migrate.NewMigrations()
	if err := known.Discover(files); err != nil {
		t.Fatal(err)
	}
	err := s.run(t.Context(), migrate.NewMigrator(s.db, known))
	if err != nil || len(copies(t, databaseFile(t, home))) != 0 {
		t.Error("run:", err, copies(t, databaseFile(t, home)))
	}
}

// TestLock checks that zk waits while another zk holds bun's lock, and that
// one that is never released ends in an error that says what to do.
func TestLock(t *testing.T) {
	home := t.TempDir()
	path := databaseFile(t, home)
	other := migrate.NewMigrator(raw(t, path, listSchema),
		migrate.NewMigrations())
	if err := errors.Join(
		other.Init(t.Context()), other.Lock(t.Context()),
	); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	_, err := Open(short, home)
	if err == nil || !strings.Contains(err.Error(),
		"delete the rows of its table bun_migration_locks") {
		t.Error("a held lock:", err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		<-time.After(200 * time.Millisecond)
		if err := other.Unlock(t.Context()); err != nil {
			t.Error(err)
		}
	})
	checkKept(t, opened(t, home))
	wg.Wait()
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
		if _, err := Open(t.Context(), home); err == nil {
			t.Fatal("Open worked with", blocked)
		}
		left := column(t, db, `select name from bun_migrations
			union all select table_name from bun_migration_locks`)
		if len(left) != 0 {
			t.Error("noted or locked:", left)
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
