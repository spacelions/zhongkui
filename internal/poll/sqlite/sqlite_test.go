package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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

// TestKeepOnlyItsRowAndExactJSONShape checks that saves touch only poll rows,
// omit empty optional fields, and write all 8 exact JSON field names when set,
// and each following entry's 3 field names with their values.
func TestKeepOnlyItsRowAndExactJSONShape(t *testing.T) {
	const (
		branches = `{"o/r":{"sha":"aaaa"}}`
		service  = `{"pid":7,"version":"v1","started":"2026-01-02T03:04:05Z"}`
		reviews  = `{"o/r#1":{"criteria":"c"}}`
	)
	s, home := opened(t,
		`insert into forge_polls values ('seen', '{"a":"b"}')`,
		`insert into forge_polls values ('main_branches', '`+branches+`')`,
		`insert into state values ('service', '`+service+`')`,
		`insert into state values ('reviews', '`+reviews+`')`)
	st := New(s)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	err := st.SaveTracker(t.Context(), poll.Record{Failure: "no", Responded: at})
	if err == nil {
		err = st.SaveForge(t.Context(), poll.Record{
			Started:       at,
			Following:     []poll.Entry{{Repository: "o/r", Project: "p", Name: "one"}},
			Asked:         at,
			Responded:     at.Add(time.Hour),
			Failure:       "moved",
			Redirected:    true,
			Until:         at.Add(2 * time.Hour),
			FollowedSince: map[string]time.Time{"o/r": at},
		})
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
	// Verify all 8 exact JSON field names when optional fields are populated.
	var rawForge string
	if err := database(t, home).QueryRowContext(t.Context(),
		`select value from state where name = 'github'`,
	).Scan(&rawForge); err != nil {
		t.Fatal(err)
	}
	var fullFields map[string]any
	if err := json.Unmarshal([]byte(rawForge), &fullFields); err != nil {
		t.Fatal(err)
	}
	var fullKeys []string
	for k := range fullFields {
		fullKeys = append(fullKeys, k)
	}
	slices.Sort(fullKeys)
	wantFullKeys := []string{
		"answered", "asked", "failure", "followedSince",
		"following", "redirected", "service", "until",
	}
	followedMap, hasMap := fullFields["followedSince"].(map[string]any)
	if !slices.Equal(fullKeys, wantFullKeys) ||
		fullFields["redirected"] != true ||
		!hasMap || followedMap["o/r"] == nil {
		t.Errorf("full stored JSON = %s (keys=%v); want %v",
			rawForge, fullKeys, wantFullKeys)
	}
	// Verify the exact JSON field names of each following entry, each with
	// its own value.
	entries, _ := fullFields["following"].([]any)
	var entry map[string]any
	if len(entries) == 1 {
		entry, _ = entries[0].(map[string]any)
	}
	wantEntry := map[string]any{
		"repository": "o/r", "project": "p", "name": "one",
	}
	if !maps.Equal(entry, wantEntry) {
		t.Errorf("stored following = %v; want [%v]",
			fullFields["following"], wantEntry)
	}
	// The other rows of table state, and the rows of forge_polls, remain
	// byte for byte as they were.
	all := lines(t, home, `select name || '=' || value from state
		where name not in ('linear', 'github') order by name`)
	want := []string{"reviews=" + reviews, "service=" + service}
	if !slices.Equal(all, want) {
		t.Errorf("other rows of state = %q; want %q", all, want)
	}
	all = lines(t, home,
		`select name || '=' || value from forge_polls order by name`)
	want = []string{"main_branches=" + branches, `seen={"a":"b"}`}
	if !slices.Equal(all, want) {
		t.Errorf("rows of forge_polls = %q; want %q", all, want)
	}
}

// lines returns the one text column of each row that query selects.
func lines(t *testing.T, home, query string) []string {
	t.Helper()
	rows, err := database(t, home).QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var all []string
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			t.Fatal(err)
		}
		all = append(all, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return all
}

// TestReadFails checks that Load returns an error when table state is missing.
func TestReadFails(t *testing.T) {
	s, _ := opened(t, `drop table state`)
	if _, err := New(s).Load(t.Context()); err == nil {
		t.Error("read without a table state")
	}
}

// TestRecordComesBack checks that saving and loading full tracker and forge
// records round-trips every field.
func TestRecordComesBack(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t)
	st := New(s)
	started := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	following := []poll.Entry{{Repository: "o/r", Project: "p", Name: "one"}}
	lin := poll.Record{
		Started: started, Following: following, Asked: started,
		Responded: started, Failure: "no", Redirected: true, Until: started,
	}
	hub := poll.Record{
		Started:       started,
		FollowedSince: map[string]time.Time{"o/r": started},
	}
	err := st.SaveTracker(ctx, lin)
	if err == nil {
		err = st.SaveForge(ctx, hub)
	}
	got, readErr := st.Load(ctx)
	want := poll.Records{Tracker: lin, Forge: hub}
	if err != nil || readErr != nil || !reflect.DeepEqual(got, want) {
		t.Error(got, err, readErr)
	}
}

// TestPollRowOfMain checks that a pre-existing state row with all 8 keys plus
// unknown legacy fields loads cleanly and is replaced on save.
func TestPollRowOfMain(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t, `insert into state values ('github',
		'{"service":"2026-01-02T03:04:05Z","following":null,`+
		`"asked":"2026-01-02T03:04:05Z","answered":"2026-01-02T03:04:05Z",`+
		`"failure":"","redirected":true,"until":"0001-01-01T00:00:00Z",`+
		`"followedSince":{"o/r":"2026-01-02T03:04:05Z"},`+
		`"seen":{"PR_1":"m1"},"main":{"o/r":{"sha":"abc"}}}')`)
	st := New(s)
	responded := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	got, err := st.Load(ctx)
	if err != nil || !got.Forge.Responded.Equal(responded) ||
		!got.Forge.Redirected ||
		!got.Forge.FollowedSince["o/r"].Equal(responded) {
		t.Fatal(got.Forge, err)
	}
	if err := st.SaveForge(ctx, poll.Record{Failure: "down"}); err != nil {
		t.Fatal(err)
	}
	if got, err := st.Load(ctx); err != nil || got.Forge.Failure != "down" {
		t.Error(got.Forge, err)
	}
}

// TestRowsOfAnEarlierZK checks that sparse rows from earlier zk versions load
// missing fields and absent rows as zero values.
func TestRowsOfAnEarlierZK(t *testing.T) {
	s, _ := opened(t, `insert into state values
		('linear', '{"answered":"2026-01-02T03:04:05Z"}')`)
	got, err := New(s).Load(t.Context())
	want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err != nil || !got.Tracker.Responded.Equal(want) ||
		!got.Tracker.Started.IsZero() || !got.Forge.Responded.IsZero() {
		t.Error(got, err)
	}
}

// TestOthersRowsNotRead checks that Load reads only poll's own rows: broken
// rows of the service's record and of the review decisions, which other
// parts of zk keep, do not stop it.
func TestOthersRowsNotRead(t *testing.T) {
	s, _ := opened(t,
		`insert into state values ('service', 'not JSON')`,
		`insert into state values ('reviews', 'not JSON')`,
		`insert into state values
			('linear', '{"answered":"2026-01-02T03:04:05Z"}')`,
		`insert into state values ('github', '{"failure":"down"}')`)
	got, err := New(s).Load(t.Context())
	want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err != nil || !got.Tracker.Responded.Equal(want) ||
		got.Forge.Failure != "down" {
		t.Error(got, err)
	}
}

// TestBrokenRecordAndIgnoredUnknownRow checks that corrupt poll rows fail
// naming the row while unrelated unknown rows are ignored.
func TestBrokenRecordAndIgnoredUnknownRow(t *testing.T) {
	for _, name := range []string{trackerRow, forgeRow} {
		s, _ := opened(t, `insert into state values ('`+name+`', 'not JSON')`)
		want := fmt.Sprintf("poll record %q: a stored JSON text", name)
		if _, err := New(s).Load(t.Context()); err == nil ||
			!strings.Contains(err.Error(), want) {
			t.Error("read a broken record", name, err)
		}
	}
	s, _ := opened(t, `insert into state values ('future', 'not JSON')`)
	if _, err := New(s).Load(t.Context()); err != nil {
		t.Error("read a row that is no record:", err)
	}
}

// TestSaveFailsAndRefusesZeroRecord checks DB aborts, canceled contexts,
// JSON marshal errors, and ErrRecord refusal on zero records without
// overwriting stored rows.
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
	badTime := poll.Record{
		Asked: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	if err := st.SaveForge(t.Context(), badTime); err == nil {
		t.Error("saved a record that JSON cannot marshal")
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

// TestOddValuesStayPlainStrings checks that SQL-like text and NUL bytes inside
// historical following entries and failure messages round-trip verbatim.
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
