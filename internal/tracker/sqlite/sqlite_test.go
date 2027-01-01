package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker"
)

func opened(t *testing.T) (store.Store, string) {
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
	return s, home
}

func rawDB(t *testing.T, home string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(
		home, "Library", "Application Support", "zk", "zk.db",
	)+"?_pragma=busy_timeout(5000)")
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

func execRaw(t *testing.T, home string, statements ...string) {
	t.Helper()
	db := rawDB(t, home)
	for _, stmt := range statements {
		if _, err := db.ExecContext(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
}

func column(t *testing.T, home, query string) []string {
	t.Helper()
	rows, err := rawDB(t, home).QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var all []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			t.Fatal(err)
		}
		all = append(all, value)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return all
}

func made(t *testing.T, id, project, title string, done bool) tracker.Issue {
	t.Helper()
	iss, err := tracker.NewIssue(tracker.IssueFields{
		ID: id, Identifier: "SPA-" + id, Title: title,
		Project: tracker.Project{ID: project},
		State:   tracker.State{Finished: done},
	})
	if err != nil {
		t.Fatal(err)
	}
	return iss
}

func titles(issues []tracker.Issue) []string {
	all := []string{}
	for _, i := range issues {
		all = append(all, i.Title())
	}
	return all
}

func TestSaveAndRead(t *testing.T) {
	ctx := t.Context()
	s, home := opened(t)
	st := New(s, "tracker")
	whole := strings.Repeat("a", 201) + "\nb\nc"
	err := st.Save(ctx, []tracker.Issue{
		made(t, "1", "p", "one", false),
		made(t, "2", "p", "two", true),
		made(t, "3", "q", "three", false),
	}, []tracker.Change{
		{Item: "1", Kind: "title", Old: whole, New: whole, Who: "Ada"},
		{Item: "1", Kind: "comment", Text: "\n one\n\ntwo\nthree"},
	}, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	open, openErr := st.Open(ctx, []string{"p"})
	byID, idErr := st.ByID(ctx, []string{"2", "3", "none"})
	all, allErr := st.All(ctx, []string{"p", "q"})
	if err := errors.Join(openErr, idErr, allErr); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ got, want []string }{
		"Open": {titles(open), []string{"one"}},
		"ByID": {titles(byID), []string{"two", "three"}},
		"All":  {titles(all), []string{"one", "two", "three"}},
	} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s: %q, want %q", name, c.got, c.want)
		}
	}
	rows := column(t, home, `select id || identifier || project || '|' || closed from issues order by id`)
	if want := []string{"1SPA-1p|", "2SPA-2p|finished", "3SPA-3q|"}; !slices.Equal(rows, want) {
		t.Errorf("rows: %q", rows)
	}
	written := column(t, home, `select service || item || kind || old_value ||
		'|' || new_value || who || noticed from changes order by id`)
	wantChanges := []string{
		"tracker1title" + whole + "|" + whole + "Ada2026-01-02T03:04:05Z",
		"tracker1comment|one\ntwo2026-01-02T03:04:05Z",
	}
	if !slices.Equal(written, wantChanges) {
		t.Errorf("changes: %q", written)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Empty slices return nil without querying the closed database.
	o, oe := st.Open(ctx, nil)
	b, be := st.ByID(ctx, nil)
	a, ae := st.All(ctx, nil)
	if o != nil || b != nil || a != nil || errors.Join(oe, be, ae) != nil {
		t.Errorf("empty reads touched closed DB: %v %v %v", oe, be, ae)
	}
	if _, err := st.ByID(ctx, []string{"1"}); err == nil {
		t.Error("expected error reading closed database")
	}
}

// TestLetterCase proves that every query matches project and ID exactly,
// letter case included. On the real table schema, issues whose ID and project
// differ only in letter case are kept and found apart. On columns that ignore
// letter case, only the collate binary stated in each query keeps the lookups
// exact.
func TestLetterCase(t *testing.T) {
	t.Run("real schema", func(t *testing.T) {
		s, _ := opened(t)
		st := New(s, "tracker")
		if err := st.Save(t.Context(), []tracker.Issue{
			made(t, "a", "p", "lower", false), made(t, "A", "P", "upper", false),
		}, nil, time.Now()); err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct{ project, id, title string }{
			{"p", "a", "lower"}, {"P", "A", "upper"},
		} {
			finds(t, "Open", st.Open, c.project, c.title)
			finds(t, "All", st.All, c.project, c.title)
			finds(t, "ByID", st.ByID, c.id, c.title)
		}
	})
	t.Run("columns that ignore letter case", func(t *testing.T) {
		s, home := opened(t)
		execRaw(t, home, `drop table issues`, `create table issues (
			id text primary key collate nocase check (id <> ''),
			identifier text not null collate nocase,
			project text not null collate nocase,
			closed text not null,
			issue text not null
		) strict`)
		st := New(s, "tracker")
		if err := st.Save(t.Context(), []tracker.Issue{
			made(t, "a", "p", "lower", false),
		}, nil, time.Now()); err != nil {
			t.Fatal(err)
		}
		finds(t, "Open", st.Open, "p", "lower")
		finds(t, "All", st.All, "p", "lower")
		finds(t, "ByID", st.ByID, "a", "lower")
		finds(t, "Open", st.Open, "P")
		finds(t, "All", st.All, "P")
		finds(t, "ByID", st.ByID, "A")
	})
}

// finds checks that read, given key alone, finds the issues titled want.
func finds(
	t *testing.T, name string,
	read func(context.Context, []string) ([]tracker.Issue, error),
	key string, want ...string,
) {
	t.Helper()
	got, err := read(t.Context(), []string{key})
	if err != nil || !slices.Equal(titles(got), want) {
		t.Errorf("%s(%q) = %q, %v; want %q", name, key, titles(got), err, want)
	}
}

func TestSaveNothingOnError(t *testing.T) {
	ctx := t.Context()
	s, home := opened(t)
	st := New(s, "tracker")
	bad, err := tracker.NewIssue(tracker.IssueFields{
		ID: "2", Identifier: "SPA-2", Project: tracker.Project{ID: "p"},
		CreatedAt: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Save(ctx, []tracker.Issue{made(t, "1", "p", "one", false), bad},
		[]tracker.Change{{Item: "1", Kind: "comment"}}, time.Now()); err == nil {
		t.Error("expected marshal error")
	}
	if err := st.Save(ctx, []tracker.Issue{{}}, nil, time.Now()); !errors.Is(err, tracker.ErrIssue) {
		t.Errorf("zero issue err = %v; want ErrIssue", err)
	}
	if err := New(s, " ").Save(ctx, nil, nil, time.Now()); err == nil {
		t.Error("expected blank service error")
	}
	rows := column(t, home, `select count(*) from issues union all select count(*) from changes`)
	if !slices.Equal(rows, []string{"0", "0"}) {
		t.Errorf("kept rows: %v", rows)
	}
}

func TestSameRowsStay(t *testing.T) {
	ctx := t.Context()
	s, home := opened(t)
	execRaw(t, home,
		`create table issue_writes (n integer not null)`,
		`create trigger count_ins after insert on issues begin insert into issue_writes values (1); end`,
		`create trigger count_upd after update on issues begin insert into issue_writes values (1); end`,
	)
	st := New(s, "tracker")
	issFields := tracker.IssueFields{
		ID: "a", Identifier: "SPA-1", Title: "one",
		Project: tracker.Project{ID: "p"},
	}
	saveAndCount := func(f tracker.IssueFields) int {
		t.Helper()
		iss, err := tracker.NewIssue(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.Save(ctx, []tracker.Issue{iss}, nil, time.Time{}); err != nil {
			t.Fatal(err)
		}
		n, err := strconv.Atoi(column(t, home, `select count(*) from issue_writes`)[0])
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	var written []int
	prev := saveAndCount(issFields)
	for _, mutate := range []func(){
		func() {},
		func() { issFields.Identifier = "SPA-2" },
		func() { issFields.Project.ID = "q" },
		func() { issFields.State.Finished = true },
		func() { issFields.Title = "two" },
	} {
		mutate()
		cur := saveAndCount(issFields)
		written = append(written, cur-prev)
		prev = cur
	}
	if !slices.Equal(written, []int{0, 1, 1, 1, 1}) {
		t.Errorf("written = %v, want [0 1 1 1 1]", written)
	}
}

func TestBrokenRows(t *testing.T) {
	ctx := t.Context()
	for name, payload := range map[string]string{
		"non-JSON":           "no JSON",
		"unsupported format": `{"format":2,"id":"b"}`,
		"mismatched id":      `{"format":1,"id":"other"}`,
		"empty id":           `{"format":1,"id":""}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, home := opened(t)
			execRaw(t, home, fmt.Sprintf(
				`insert into issues values ('b', 'SPA-2', 'p', '', '%s')`, payload,
			))
			st := New(s, "tracker")
			_, openErr := st.Open(ctx, []string{"p"})
			_, byIDErr := st.ByID(ctx, []string{"b"})
			_, allErr := st.All(ctx, []string{"p"})
			for readName, err := range map[string]error{
				"Open": openErr, "ByID": byIDErr, "All": allErr,
			} {
				if err == nil ||
					!strings.Contains(err.Error(), "a stored JSON text") ||
					!strings.Contains(err.Error(), `"b"`) ||
					!strings.Contains(err.Error(), `"SPA-2"`) {
					t.Errorf("%s: %v", readName, err)
				}
			}
		})
	}
}

const odd = `'?0 ?'); drop table issues; --`

func TestOddValues(t *testing.T) {
	ctx := t.Context()
	s, home := opened(t)
	st := New(s, "tracker")
	project := "p" + odd
	open, err := tracker.NewIssue(tracker.IssueFields{
		ID: "a" + odd, Identifier: "SPA-1" + odd, Title: odd + "\x00 after",
		Project: tracker.Project{ID: project},
	})
	if err != nil {
		t.Fatal(err)
	}
	closed := made(t, "b", "q", odd+"\x00 after", true)
	if err := st.Save(ctx, []tracker.Issue{open, closed}, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := st.Open(ctx, []string{project})
	byID, idErr := st.ByID(ctx, []string{"a" + odd, "b"})
	if err = errors.Join(err, idErr); err != nil ||
		len(got) != 1 || got[0].ID() != "a"+odd ||
		got[0].Title() != odd+"\x00 after" || len(byID) != 2 {
		t.Error(got, byID, err)
	}
	identifiers := column(t, home, `select identifier from issues where id <> 'b'`)
	if !slices.Equal(identifiers, []string{"SPA-1" + odd}) {
		t.Errorf("identifier: %q", identifiers)
	}
	if _, err := st.Open(ctx, []string{project + "\x00"}); err == nil {
		t.Error("expected NUL error in Open")
	}
	if _, err := st.ByID(ctx, []string{"b\x00"}); err == nil {
		t.Error("expected NUL error in ByID")
	}
	// An issue whose ID holds a NUL byte cannot be made, so Save is never
	// handed one (SPA-335).
	if _, err := tracker.NewIssue(tracker.IssueFields{ID: "c\x00"}); !errors.Is(err, tracker.ErrIssue) {
		t.Error("expected NewIssue to refuse a NUL byte in the ID")
	}
	if all, err := st.All(ctx, []string{project, "q", "p"}); err != nil || len(all) != 2 {
		t.Error("written:", all, err)
	}
}

func TestCutShortAndWriteRefusal(t *testing.T) {
	ctx := t.Context()
	s, home := opened(t)
	st := New(s, "tracker")
	names := []tracker.List{
		tracker.ListHistory, tracker.ListLinks, tracker.ListLinkedFrom,
		tracker.ListAttachments, tracker.ListComments,
	}
	for _, listName := range names {
		iss, err := tracker.NewIssue(tracker.IssueFields{
			ID: "I1", Identifier: "SPA-1", Project: tracker.Project{ID: "p"},
			CutShort: []tracker.List{listName},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.Save(ctx, []tracker.Issue{iss}, nil, time.Now()); err != nil {
			t.Fatal(err)
		}
		got, err := st.All(ctx, []string{"p"})
		if err != nil || len(got) != 1 || !slices.Equal(got[0].CutShort(), []tracker.List{listName}) {
			t.Errorf("%q: got %v, %v", listName, got, err)
		}
	}
	execRaw(t, home,
		`create trigger refuse_issues before insert on issues begin select raise(abort, 'no'); end`,
	)
	if err := st.Save(ctx, []tracker.Issue{made(t, "z", "p", "z", false)}, nil, time.Now()); err == nil {
		t.Error("expected refused write error")
	}
}

func TestMigratedFullRowRoundTrip(t *testing.T) {
	home := t.TempDir()
	// Seed pre-migration schema matching 20261226000001..20261228000001 with realistic rows.
	s0 := store.New(home)
	if err := s0.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s0.Close(); err != nil {
		t.Fatal(err)
	}
	// Roll back only the domain-format migration so store.Open re-runs it over legacy rows.
	execRaw(t, home,
		`drop trigger issues_require_domain_format`,
		`delete from bun_migrations where name = '20261231000001'`,
	)
	var rawComments []string
	var wantComments []tracker.Comment
	for i := range 12 {
		id := fmt.Sprintf("c%d", i+1)
		created := time.Date(2026, 1, 4, 0, i, 0, 0, time.UTC)
		edited := "0001-01-01T00:00:00Z"
		var editedAt time.Time
		if i == 0 {
			editedAt = time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
			edited = editedAt.Format(time.RFC3339)
		}
		rawComments = append(rawComments, fmt.Sprintf(
			`{"id":%q,"body":"note %d","createdAt":%q,"url":"https://c/%d",`+
				`"user":{"name":"%s"},"botActor":{"name":"%s"},"externalUser":{"name":"%s"},`+
				`"editedAt":%q,"sourceActor":%s%s}`,
			id, i+1, created.Format(time.RFC3339), i+1,
			func() string {
				if i%3 == 0 {
					return "Bob"
				}
				return ""
			}(),
			func() string {
				if i%3 == 1 {
					return "bot"
				}
				return ""
			}(),
			func() string {
				if i%3 == 2 {
					return "guest"
				}
				return ""
			}(),
			edited,
			func() string {
				if i%2 == 1 {
					return `{"name":"api"}`
				}
				return "null"
			}(),
			func() string {
				if i == 11 {
					return `,"parent":{"id":"c1"}`
				}
				return ""
			}(),
		))
		author := []string{"Bob", "bot", "guest"}[i%3]
		parent := ""
		if i == 11 {
			parent = "c1"
		}
		wantComments = append(wantComments, tracker.Comment{
			ID: id, Parent: parent, Author: author, ThroughProgram: i%2 == 1,
			Body: fmt.Sprintf("note %d", i+1), URL: fmt.Sprintf("https://c/%d", i+1),
			CreatedAt: created, EditedAt: editedAt,
		})
	}
	linkCases := []struct {
		url string
		pr  bool
	}{
		{"https://github.com/o/r/pull/1", true},
		{"https://github.com/o.1/r-2/pull/999", true},
		{"https://github.com/o/r/pull/1/files", false},
		{"https://github.com/o/r/pull/abc", false},
		{"https://github.com/o/r/pull/", false},
		{"https://github.com/o/r/issues/1", false},
		{"https://gitlab.com/o/r/pull/1", false},
		{"https://github.com/o//pull/1", false},
		{"https://github.com//r/pull/1", false},
		{"https://github.com/o/r/pull/1?x=2", false},
		{"http://github.com/o/r/pull/1", false},
		{"https://github.com/o/r/pull/0", true},
		{"https://github.com/A_B/C_D/pull/42", true},
		{"https://github.com/o/r/pulls/1", false},
		{"https://github.com/o/r/pull/1#frag", false},
		{"https://github.com/a/b/c/pull/1", false},
		{"https://github.com/a b/r/pull/1", false},
		{"https://github.com/o/r/pull/-1", false},
		{"https://github.com/o/r/pull/1/", false},
		{"https://github.com/o/r/pull/1234567890", true},
		{"https://example.com/pull/1", false},
		{"", false},
		{"https://github.com/o/r/pull/1a", false},
	}
	var rawAttachments []string
	var wantAttachments []tracker.Attachment
	for i, lc := range linkCases {
		id := fmt.Sprintf("a%d", i+1)
		rawAttachments = append(rawAttachments, fmt.Sprintf(`{"id":%q,"url":%q}`, id, lc.url))
		wantAttachments = append(wantAttachments, tracker.Attachment{ID: id, URL: lc.url, PullRequest: lc.pr})
	}
	legacyFull := `{"id":"I1","identifier":"SPA-7","title":"Title",` +
		`"url":"https://example.invalid/i/SPA-7","description":"Desc","priorityLabel":"High",` +
		`"archivedAt":"","state":{"name":"In Progress","type":"started"},` +
		`"project":{"id":"p","name":"one"},"projectMilestone":{"id":"m","name":"M3"},` +
		`"stateHistory":{"nodes":[{"startedAt":"2026-01-02T00:00:00Z","endedAt":"2026-01-03T00:00:00Z",` +
		`"state":{"name":"Todo","type":"unstarted"}},` +
		`{"startedAt":"2026-01-03T00:00:00Z","endedAt":"2026-01-04T00:00:00Z",` +
		`"state":{"name":"Done","type":"completed"}}],"pageInfo":{"hasPreviousPage":true}},` +
		`"relations":{"pageInfo":{"hasNextPage":true},"nodes":[{"type":"blocks","relatedIssue":{"identifier":"SPA-8"}}]},` +
		`"inverseRelations":{"pageInfo":{"hasNextPage":true},"nodes":[{"type":"related","issue":{"identifier":"SPA-6"}},` +
		`{"type":"blocks","issue":{"identifier":"SPA-5"}}]},` +
		`"attachments":{"pageInfo":{"hasNextPage":true},"nodes":[` + strings.Join(rawAttachments, ",") + `]},` +
		`"comments":{"pageInfo":{"hasNextPage":true},"nodes":[` + strings.Join(rawComments, ",") + `]},` +
		`"createdAt":"2026-01-01T00:00:00Z","addedToProjectAt":"2026-01-01T00:00:00Z","creator":{"name":"Ada"}}`
	legacyNull := `{"id":"I2","identifier":"SPA-8","title":"Nulls","archivedAt":"2026-01-06T00:00:00Z",` +
		`"project":{"id":"p","name":"one"},"state":{"name":"Done","type":"completed"},` +
		`"stateHistory":{"nodes":null},"relations":{"nodes":null},` +
		`"inverseRelations":{"nodes":null},"attachments":{"nodes":null},"comments":{"nodes":null}}`
	execRaw(t, home,
		`insert into issues values ('I1', 'SPA-7', 'p', '', '`+strings.ReplaceAll(legacyFull, `'`, `''`)+`')`,
		`insert into issues values ('I2', 'SPA-8', 'p', 'finished', '`+legacyNull+`')`,
		`insert into issues values ('I3', 'SPA-9', 'q', '', 'not JSON')`,
	)
	s := store.New(home)
	if err := s.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	st := New(s, "tracker")
	got, err := st.All(t.Context(), []string{"p"})
	if err != nil || len(got) != 2 {
		t.Fatalf("All(p) = %v, %v", got, err)
	}
	d := func(day int) time.Time { return time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC) }
	wantFull, err := tracker.NewIssue(tracker.IssueFields{
		ID: "I1", Identifier: "SPA-7", Title: "Title",
		URL: "https://example.invalid/i/SPA-7", Description: "Desc", Priority: "High",
		State:     tracker.State{Name: "In Progress", TypeText: "started"},
		Project:   tracker.Project{ID: "p", Name: "one"},
		Milestone: tracker.Milestone{ID: "m", Name: "M3"},
		Creator:   "Ada", CreatedAt: d(1), AddedToProjectAt: d(1),
		History: []tracker.StateChange{{
			StartedAt: d(2), EndedAt: d(3), State: tracker.State{Name: "Todo", TypeText: "unstarted"},
		}, {
			StartedAt: d(3), EndedAt: d(4), State: tracker.State{Name: "Done", TypeText: "completed", Finished: true},
		}},
		Links: []tracker.Link{{Text: "blocks", Identifier: "SPA-8", Blocks: true}},
		LinkedFrom: []tracker.Link{
			{Text: "related", Identifier: "SPA-6"},
			{Text: "blocks", Identifier: "SPA-5", Blocks: true},
		},
		Attachments: wantAttachments, Comments: wantComments,
		CutShort: []tracker.List{
			tracker.ListHistory, tracker.ListLinks, tracker.ListLinkedFrom,
			tracker.ListAttachments, tracker.ListComments,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantNull, err := tracker.NewIssue(tracker.IssueFields{
		ID: "I2", Identifier: "SPA-8", Title: "Nulls", ArchivedAt: d(6),
		Project: tracker.Project{ID: "p", Name: "one"},
		State:   tracker.State{Name: "Done", TypeText: "completed", Finished: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got[0], wantFull) {
		t.Errorf("migrated full row mismatch:\ngot:  %+v\nwant: %+v", got[0], wantFull)
	}
	if !reflect.DeepEqual(got[1], wantNull) {
		t.Errorf("migrated null-lists row mismatch:\ngot:  %+v\nwant: %+v", got[1], wantNull)
	}
	filled(t, "IssueFields",
		reflect.ValueOf(issueFieldsOf(got[0])), reflect.ValueOf(issueFieldsOf(got[1])))
	if changed := tracker.Changes(got, []tracker.Issue{wantFull, wantNull}, nil,
		map[string]time.Time{"p": {}}); len(changed) != 0 {
		t.Errorf("false changes after migration: %+v", changed)
	}
	// Saving both full issues into a fresh store preserves every field.
	sSaved, _ := opened(t)
	stSaved := New(sSaved, "tracker")
	if err := stSaved.Save(t.Context(), []tracker.Issue{wantFull, wantNull}, nil, d(7)); err != nil {
		t.Fatal(err)
	}
	savedGot, err := stSaved.All(t.Context(), []string{"p"})
	if err != nil || !reflect.DeepEqual(savedGot, []tracker.Issue{wantFull, wantNull}) {
		t.Errorf("saved round-trip mismatch: got=%+v err=%v", savedGot, err)
	} else {
		filled(t, "SavedIssueFields",
			reflect.ValueOf(issueFieldsOf(savedGot[0])), reflect.ValueOf(issueFieldsOf(savedGot[1])))
	}
	// Corrupt non-JSON row stayed untouched and fails closed on read.
	if _, err := st.All(t.Context(), []string{"q"}); err == nil ||
		!strings.Contains(err.Error(), `"I3"`) || !strings.Contains(err.Error(), `"SPA-9"`) {
		t.Errorf("corrupt row err = %v", err)
	}
	// Trigger refuses legacy valid JSON on insert and upsert, while permitting corrupt non-JSON.
	db := rawDB(t, home)
	if _, err := db.ExecContext(t.Context(),
		`insert into issues values ('legacy1', 'SPA-10', 'p', '', '{"id":"legacy1"}')`,
	); err == nil {
		t.Error("trigger allowed legacy insert")
	}
	if _, err := db.ExecContext(t.Context(),
		`insert into issues values ('I1', 'SPA-7', 'p', '', '{"id":"I1"}') `+
			`on conflict (id) do update set issue = excluded.issue`,
	); err == nil {
		t.Error("trigger allowed legacy upsert")
	}
	if _, err := db.ExecContext(t.Context(),
		`insert into issues values ('rawbad', 'SPA-11', 'r', '', 'no JSON')`,
	); err != nil {
		t.Errorf("trigger blocked corrupt non-JSON insert: %v", err)
	}
}

func issueFieldsOf(i tracker.Issue) tracker.IssueFields {
	return tracker.IssueFields{
		ID: i.ID(), Identifier: i.Identifier(), Title: i.Title(), URL: i.URL(),
		Description: i.Description(), Priority: i.Priority(), State: i.State(),
		Project: i.Project(), Milestone: i.Milestone(), Creator: i.Creator(),
		CreatedAt: i.CreatedAt(), AddedToProjectAt: i.AddedToProjectAt(),
		ArchivedAt: i.ArchivedAt(), History: i.History(), Links: i.Links(),
		LinkedFrom: i.LinkedFrom(), Attachments: i.Attachments(),
		Comments: i.Comments(), CutShort: i.CutShort(),
	}
}

// filled fails for each field of vs that is zero in all of them, going into
// every element of each slice, so that a field added to IssueFields or its
// nested types is read back too.
func filled(t *testing.T, path string, vs ...reflect.Value) {
	t.Helper()
	var flat []reflect.Value
	for _, v := range vs {
		if v.Kind() == reflect.Slice {
			for i := range v.Len() {
				flat = append(flat, v.Index(i))
			}
		} else {
			flat = append(flat, v)
		}
	}
	if !slices.ContainsFunc(flat, func(v reflect.Value) bool {
		return !v.IsZero()
	}) {
		t.Errorf("%s is not read", path)
		return
	}
	if flat[0].Kind() != reflect.Struct ||
		flat[0].Type() == reflect.TypeFor[time.Time]() {
		return
	}
	for i := range flat[0].NumField() {
		fields := make([]reflect.Value, 0, len(flat))
		for _, v := range flat {
			fields = append(fields, v.Field(i))
		}
		filled(t, path+"."+flat[0].Type().Field(i).Name, fields...)
	}
}
