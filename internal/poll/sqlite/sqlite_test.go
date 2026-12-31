package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/poll"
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
	for _, statement := range statements {
		if _, err := database(t, home).ExecContext(t.Context(),
			statement); err != nil {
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

func TestKeepOnlyItsRowAndExactJSONShape(t *testing.T) {
	const branches = `{"o/r":{"sha":"aaaa"}}`
	s, home := opened(t,
		`insert into github_polls values ('seen', '{"a":"b"}')`,
		`insert into github_polls values ('main_branches', '`+branches+`')`)
	st := New(s)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	err := st.SaveTracker(t.Context(), poll.Record{Failure: "no", Responded: at})
	if err == nil {
		err = st.SaveForge(t.Context(), poll.Record{Responded: at.Add(time.Hour)})
	}
	got, readErr := st.Load(t.Context())
	if err != nil || readErr != nil || got.Tracker.Failure != "no" ||
		!got.Tracker.Responded.Equal(at) ||
		!got.Forge.Responded.Equal(at.Add(time.Hour)) {
		t.Error(got, err, readErr)
	}
	// Verify exact JSON field names and omitempty behavior on table state.
	var rawTracker string
	if err := database(t, home).QueryRowContext(t.Context(),
		`select value from state where name = 'linear'`,
	).Scan(&rawTracker); err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(rawTracker), &fields); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range fields {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	wantKeys := []string{
		"answered", "asked", "failure", "following", "service", "until",
	}
	if !slices.Equal(keys, wantKeys) {
		t.Errorf("stored JSON keys = %v; want %v", keys, wantKeys)
	}
	// Unrelated github_polls rows remain untouched.
	rows, err := database(t, home).QueryContext(t.Context(),
		`select name || '=' || value from github_polls order by name`)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			t.Fatal(err)
		}
		all = append(all, r)
	}
	want := []string{"main_branches=" + branches, `seen={"a":"b"}`}
	if rows.Err() != nil || !slices.Equal(all, want) {
		t.Error(all, rows.Err())
	}
}

func TestReadFails(t *testing.T) {
	s, _ := opened(t, `drop table state`)
	if _, err := New(s).Load(t.Context()); err == nil {
		t.Error("read without a table state")
	}
}

func TestRecordComesBack(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t, `insert into following values ('o/r', 'p', 'one')`)
	st := New(s)
	started := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	following := []poll.Entry{{Repository: "o/r", Project: "p", Name: "one"}}
	lin := poll.Record{
		Service: started, Following: following, Asked: started,
		Responded: started, Failure: "no", Redirected: true, Until: started,
	}
	hub := poll.Record{
		Service:       started,
		FollowedSince: map[string]time.Time{"o/r": started},
	}
	err := s.Started(ctx, store.Service{PID: 7, Started: started})
	if err == nil {
		err = st.SaveTracker(ctx, lin)
	}
	if err == nil {
		err = st.SaveForge(ctx, hub)
	}
	got, readErr := st.Load(ctx)
	want := poll.Records{Started: started, Tracker: lin, Forge: hub}
	if err != nil || readErr != nil || !reflect.DeepEqual(got, want) {
		t.Error(got, err, readErr)
	}
}

func TestPollRowOfMain(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t, `insert into state values ('github',
		'{"service":"2026-01-02T03:04:05Z","following":null,`+
		`"asked":"2026-01-02T03:04:05Z","answered":"2026-01-02T03:04:05Z",`+
		`"failure":"","until":"0001-01-01T00:00:00Z",`+
		`"seen":{"PR_1":"m1"},"main":{"o/r":{"sha":"abc"}}}')`)
	st := New(s)
	responded := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	got, err := st.Load(ctx)
	if err != nil || !got.Forge.Responded.Equal(responded) {
		t.Fatal(got.Forge, err)
	}
	if err := st.SaveForge(ctx, poll.Record{Failure: "down"}); err != nil {
		t.Fatal(err)
	}
	if got, err := st.Load(ctx); err != nil || got.Forge.Failure != "down" {
		t.Error(got.Forge, err)
	}
}

func TestRowsOfAnEarlierZK(t *testing.T) {
	s, _ := opened(t, `insert into state values
		('linear', '{"answered":"2026-01-02T03:04:05Z"}')`)
	got, err := New(s).Load(t.Context())
	want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err != nil || !got.Tracker.Responded.Equal(want) ||
		!got.Tracker.Service.IsZero() || !got.Forge.Responded.IsZero() ||
		!got.Started.IsZero() {
		t.Error(got, err)
	}
}

func TestBrokenRecordAndIgnoredUnknownRow(t *testing.T) {
	for _, name := range []string{trackerRow, forgeRow} {
		s, _ := opened(t, `insert into state values ('`+name+`', 'not JSON')`)
		if _, err := New(s).Load(t.Context()); err == nil ||
			!strings.Contains(err.Error(), "a stored JSON text") {
			t.Error("read a broken record", name, err)
		}
	}
	s, _ := opened(t, `insert into state values ('future', 'not JSON')`)
	if _, err := New(s).Load(t.Context()); err != nil {
		t.Error("read a row that is no record:", err)
	}
}

func TestSaveFailsAndRefusesZeroRecord(t *testing.T) {
	s, _ := opened(t, `create trigger refuse before insert on state
		begin select raise(abort, 'no'); end`)
	st := New(s)
	nonZero := poll.Record{Failure: "down"}
	if err := st.SaveForge(t.Context(), nonZero); err == nil {
		t.Error("kept a refused record")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := st.SaveForge(canceled, nonZero); err == nil {
		t.Error("kept with a canceled context")
	}

	okStore, _ := opened(t)
	ok := New(okStore)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	good := poll.Record{FollowedSince: map[string]time.Time{"o/r": at}}
	if err := ok.SaveTracker(t.Context(), good); err != nil {
		t.Fatal(err)
	}
	if err := ok.SaveForge(t.Context(), good); err != nil {
		t.Fatal(err)
	}
	if err := ok.SaveTracker(t.Context(), poll.Record{}); !errors.Is(
		err, poll.ErrRecord,
	) {
		t.Errorf("SaveTracker(zero) = %v; want ErrRecord", err)
	}
	if err := ok.SaveForge(t.Context(), poll.Record{}); !errors.Is(
		err, poll.ErrRecord,
	) {
		t.Errorf("SaveForge(zero) = %v; want ErrRecord", err)
	}
	got, err := ok.Load(t.Context())
	if err != nil || !reflect.DeepEqual(got.Tracker, good) ||
		!reflect.DeepEqual(got.Forge, good) {
		t.Errorf("zero save overwrote good record: %+v, %v", got, err)
	}
}

func TestOddValuesStayPlainStrings(t *testing.T) {
	const odd = `'?0 ?'); drop table issues; --`
	s, _ := opened(t)
	st := New(s)
	following := []poll.Entry{
		{Repository: "o/r" + odd, Project: "p" + odd, Name: odd},
	}
	err := st.SaveTracker(t.Context(), poll.Record{
		Following: following, Failure: odd + "\x00",
	})
	got, readErr := st.Load(t.Context())
	if err != nil || readErr != nil ||
		!slices.Equal(got.Tracker.Following, following) ||
		got.Tracker.Failure != odd+"\x00" {
		t.Error(got.Tracker, err, readErr)
	}
}
