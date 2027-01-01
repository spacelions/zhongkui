package sqlite

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/daemon"
	"github.com/spacelions/zhongkui/internal/store"
)

// today is a service's record as today's zk writes it, and as every zk before
// it did.
const today = `{"pid":7,"version":"v1",` +
	`"started":"2026-01-02T03:04:05.000000006+08:00"}`

// todayStarted is the start time in today.
var todayStarted = time.Date(2026, 1, 2, 3, 4, 5, 6,
	time.FixedZone("", 8*60*60))

// opened returns an open store on a new home, after making each statement on
// its database, and the home.
func opened(t *testing.T, statements ...string) (store.Store, string) {
	t.Helper()
	home := t.TempDir()
	s := store.New(home)
	if err := s.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	for _, statement := range statements {
		if _, err := database(t, home).ExecContext(t.Context(),
			statement); err != nil {
			t.Fatal(err)
		}
	}
	return s, home
}

// database opens the database in home past the store.
func database(t *testing.T, home string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(store.Folder(home), "zk.db")+
		"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

// rows returns every row of table state as name=value, by name.
func rows(t *testing.T, home string) []string {
	t.Helper()
	found, err := database(t, home).QueryContext(t.Context(),
		`select name || '=' || value from state order by name`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := found.Close(); err != nil {
			t.Error(err)
		}
	}()
	var all []string
	for found.Next() {
		var r string
		if err := found.Scan(&r); err != nil {
			t.Fatal(err)
		}
		all = append(all, r)
	}
	if err := found.Err(); err != nil {
		t.Fatal(err)
	}
	return all
}

// record makes a record, or fails the test.
func record(t *testing.T, pid int, version string, started time.Time) daemon.Record {
	t.Helper()
	r, err := daemon.NewRecord(pid, version, started)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestTodaysRecord checks that a record in today's exact stored form is read,
// time zone included, and that the same record is written back byte for byte,
// in the same row and with the same keys.
func TestTodaysRecord(t *testing.T) {
	t.Parallel()
	s, home := opened(t, `insert into state values ('service', '`+today+`')`)
	st := New(s)
	got, err := st.Load(t.Context())
	_, offset := got.Started().Zone()
	if err != nil || got.PID() != 7 || got.Version() != "v1" ||
		!got.Started().Equal(todayStarted) || offset != 8*60*60 {
		t.Fatal(got, err)
	}
	started, err := st.Started(t.Context())
	if err != nil || !started.Equal(todayStarted) {
		t.Error(started, err)
	}
	if _, err := database(t, home).ExecContext(t.Context(),
		`delete from state`); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(t.Context(), got); err != nil {
		t.Fatal(err)
	}
	if all := rows(t, home); !slices.Equal(all, []string{"service=" + today}) {
		t.Errorf("written: %q; want %q", all, "service="+today)
	}
	// A record made here, not read, is written the same way.
	s, home = opened(t)
	if err := New(s).Save(t.Context(),
		record(t, 7, "v1", todayStarted)); err != nil {
		t.Fatal(err)
	}
	if all := rows(t, home); !slices.Equal(all, []string{"service=" + today}) {
		t.Errorf("written: %q; want %q", all, "service="+today)
	}
}

// TestNoRecord checks that no row gives the zero Record and a zero start
// time.
func TestNoRecord(t *testing.T) {
	t.Parallel()
	s, _ := opened(t)
	got, err := New(s).Load(t.Context())
	if err != nil || !got.IsZero() {
		t.Error(got, err)
	}
	started, err := New(s).Started(t.Context())
	if err != nil || !started.IsZero() {
		t.Error(started, err)
	}
}

// TestZeroRecordRefused checks that saving the zero Record is refused with
// ErrRecord, and leaves the kept record as it was.
func TestZeroRecordRefused(t *testing.T) {
	t.Parallel()
	s, home := opened(t, `insert into state values ('service', '`+today+`')`)
	if err := New(s).Save(t.Context(), daemon.Record{}); !errors.Is(
		err, daemon.ErrRecord,
	) {
		t.Errorf("Save(zero) = %v; want ErrRecord", err)
	}
	if all := rows(t, home); !slices.Equal(all, []string{"service=" + today}) {
		t.Errorf("rows of state = %q", all)
	}
}

// TestBrokenRecord checks that a row that is not JSON, or that holds a record
// that daemon refuses, fails closed, naming the record, in Load and in
// Started.
func TestBrokenRecord(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		value, want string
		refused     bool
	}{
		"not JSON": {
			value: `not JSON`,
			want:  `service record "service": a stored JSON text`,
		},
		"no process": {
			value:   `{"pid":0,"version":"v1","started":"2026-01-02T03:04:05Z"}`,
			want:    `service record "service": invalid service record`,
			refused: true,
		},
		"no start time": {
			value:   `{"pid":7,"version":"v1"}`,
			want:    `service record "service": invalid service record`,
			refused: true,
		},
	} {
		s, _ := opened(t,
			`insert into state values ('service', '`+c.value+`')`)
		got, err := New(s).Load(t.Context())
		if err == nil || !strings.HasPrefix(err.Error(), c.want) ||
			errors.Is(err, daemon.ErrRecord) != c.refused || !got.IsZero() {
			t.Error(name, "Load:", got, err)
		}
		started, err := New(s).Started(t.Context())
		if err == nil || !strings.HasPrefix(err.Error(), c.want) ||
			!started.IsZero() {
			t.Error(name, "Started:", started, err)
		}
	}
}

// TestOthersRowsNotTouched checks that a broken row of the review decisions,
// and the rows of poll, do not stop Load, Save or Started, and that Save
// leaves every other row byte for byte.
func TestOthersRowsNotTouched(t *testing.T) {
	t.Parallel()
	others := []string{
		`github={"failure":"down"}`, `linear=not JSON`, `reviews=not JSON`,
	}
	s, home := opened(t, `insert into state values
		('reviews', 'not JSON'), ('linear', 'not JSON'),
		('github', '{"failure":"down"}'), ('service', '`+today+`')`)
	st := New(s)
	if got, err := st.Load(t.Context()); err != nil || got.PID() != 7 {
		t.Error("Load:", got, err)
	}
	if started, err := st.Started(t.Context()); err != nil ||
		!started.Equal(todayStarted) {
		t.Error("Started:", started, err)
	}
	later := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)
	if err := st.Save(t.Context(), record(t, 8, "v2", later)); err != nil {
		t.Fatal(err)
	}
	newer := `service={"pid":8,"version":"v2","started":"2026-01-03T00:00:00Z"}`
	want := append(slices.Clone(others), newer)
	if all := rows(t, home); !slices.Equal(all, want) {
		t.Errorf("rows of state = %q; want %q", all, want)
	}
}

// TestLetterCase checks that Load reads the row service alone, letter case
// included, even on a table whose names ignore it, because its query states
// collate binary.
func TestLetterCase(t *testing.T) {
	t.Parallel()
	s, _ := opened(t, `drop table state`, `create table state (
			name text primary key collate nocase,
			value text not null
		) strict`,
		`insert into state values ('SERVICE', '`+today+`')`)
	got, err := New(s).Load(t.Context())
	if err != nil || !got.IsZero() {
		t.Error("read another row:", got, err)
	}
}

// TestFailures checks that a database without table state fails Load, Save
// and Started, and that a record whose start time JSON cannot hold is not
// saved.
func TestFailures(t *testing.T) {
	t.Parallel()
	s, _ := opened(t, `drop table state`)
	st := New(s)
	if _, err := st.Load(t.Context()); err == nil {
		t.Error("read without a table state")
	}
	if _, err := st.Started(t.Context()); err == nil {
		t.Error("read a start time without a table state")
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := st.Save(t.Context(), record(t, 7, "v1", now)); err == nil {
		t.Error("saved without a table state")
	}
	ok, _ := opened(t)
	far := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := New(ok).Save(t.Context(), record(t, 7, "v1", far)); err == nil {
		t.Error("saved a start time that JSON cannot hold")
	}
}
