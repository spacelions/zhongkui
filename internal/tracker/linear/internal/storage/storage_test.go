package storage

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/changes"
	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/response"
)

// opened returns a store in a home of its own.
func opened(t *testing.T) store.Store {
	t.Helper()
	s := store.New(t.TempDir())
	err := s.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

// column returns the one column of what query selects from s.
func column(t *testing.T, s store.Store, query string) []string {
	t.Helper()
	var all []string
	err := s.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		return tables.DB(tx).NewRaw(query).Scan(ctx, &all)
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// kept keeps these issues and changes with s, as a poll that began at asked.
func kept(
	t *testing.T, s store.Store, issues []response.LinearIssue,
	changed []changes.Change, asked time.Time,
) {
	t.Helper()
	if err := Keep(t.Context(), s, issues, changed, asked); err != nil {
		t.Fatal(err)
	}
}

// made returns an issue of project with this ID and title, finished when
// done.
func made(id, project, title string, done bool) response.LinearIssue {
	i := response.LinearIssue{ID: id, Identifier: "SPA-" + id, Title: title}
	i.Project.ID = project
	if done {
		i.State.Type = "completed"
	}
	return i
}

// titles returns the title of each issue, in order.
func titles(issues []response.LinearIssue) []string {
	all := []string{}
	for _, i := range issues {
		all = append(all, i.Title)
	}
	return all
}

// TestKeepAndRead checks that what Keep returns keeps the issues and the
// changes in one write, and that Open, These and All read them back: the open
// ones of some projects, those with some IDs, open or not, and all of some
// projects.
func TestKeepAndRead(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	whole := strings.Repeat("a", 201) + "\nb\nc"
	kept(t, s, []response.LinearIssue{
		made("1", "p", "one", false), made("2", "p", "two", true),
		made("3", "q", "three", false),
	}, []changes.Change{
		{Item: "1", Kind: "title", Old: whole, New: whole, Who: "Ada"},
		{Item: "1", Kind: "comment", Text: "\n one\n\ntwo\nthree"},
	}, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	open, openErr := Open(ctx, s, []string{"p"})
	these, theseErr := These(ctx, s, []string{"2", "3", "none"})
	all, allErr := All(ctx, s, []string{"p", "q"})
	if err := errors.Join(openErr, theseErr, allErr); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ got, want []string }{
		"Open":  {titles(open), []string{"one"}},
		"These": {titles(these), []string{"two", "three"}},
		"All":   {titles(all), []string{"one", "two", "three"}},
	} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s: %q, want %q", name, c.got, c.want)
		}
	}
	rows := column(t, s, `select id || identifier || project || '|' || closed
		from issues order by id`)
	if want := []string{"1SPA-1p|", "2SPA-2p|finished", "3SPA-3q|"}; !slices.
		Equal(rows, want) {
		t.Errorf("rows: %q", rows)
	}
	// A long text's first lines go into the new value; the old one is kept
	// whole.
	written := column(t, s, `select service || item || kind || old_value ||
		'|' || new_value || who || noticed from changes order by id`)
	wantChanges := []string{
		"linear1title" + whole + "|" + whole + "Ada2026-01-02T03:04:05Z",
		"linear1comment|one\ntwo2026-01-02T03:04:05Z",
	}
	if !slices.Equal(written, wantChanges) {
		t.Errorf("changes: %q", written)
	}
	// With no ID, These does not ask the database.
	none, err := These(ctx, s, nil)
	if err != nil || none != nil {
		t.Error("These of none:", none, err)
	}
	// A closed database fails each read that asks it.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = These(ctx, s, []string{"1"}); err == nil {
		t.Error("read a closed database")
	}
}

// TestKeepNothingOnError checks that an issue that cannot be encoded keeps
// nothing of the poll.
func TestKeepNothingOnError(t *testing.T) {
	s := opened(t)
	bad := made("2", "p", "two", false)
	bad.CreatedAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	err := Keep(t.Context(), s,
		[]response.LinearIssue{made("1", "p", "one", false), bad},
		[]changes.Change{{Item: "1", Kind: "comment"}}, time.Now())
	rows := column(t, s, `select count(*) from issues
		union all select count(*) from changes`)
	if err == nil || !slices.Equal(rows, []string{"0", "0"}) {
		t.Error("kept:", rows, err)
	}
}

// TestSameRowsStay checks that a poll writes an issue's row only when it
// changes it: all open issues come at every poll.
func TestSameRowsStay(t *testing.T) {
	s := opened(t)
	issue := made("a", "p", "one", false)
	keep := func() int {
		t.Helper()
		kept(t, s, []response.LinearIssue{issue}, nil, time.Time{})
		// The count is that of the store's one connection, since it opened.
		total, err := strconv.Atoi(column(t, s, "select total_changes()")[0])
		if err != nil {
			t.Fatal(err)
		}
		return total
	}
	before := keep()
	var written []int
	for _, change := range []func(){
		func() {},
		func() { issue.Identifier = "SPA-2" },
		func() { issue.Project.ID = "q" },
		func() { issue.State.Type = "canceled" },
		func() { issue.Title = "two" },
	} {
		change()
		after := keep()
		written = append(written, after-before)
		before = after
	}
	// Each time the row that changed, and none when none did.
	want := []int{0, 1, 1, 1, 1}
	if !slices.Equal(written, want) {
		t.Error(written)
	}
}

// TestBrokenRows checks that a stored issue that does not decode fails each
// read.
func TestBrokenRows(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	err := s.Keep(ctx, tables.Does(tables.Queries().NewRaw(
		`insert into issues values ('b', 'SPA-2', 'p', '', 'no JSON')`,
	)))
	if err != nil {
		t.Fatal(err)
	}
	_, openErr := Open(ctx, s, []string{"p"})
	_, theseErr := These(ctx, s, []string{"b"})
	_, allErr := All(ctx, s, []string{"p"})
	for name, err := range map[string]error{
		"Open": openErr, "These": theseErr, "All": allErr,
	} {
		if err == nil || !strings.Contains(err.Error(), "a stored JSON text") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// odd would end a statement that took it as its own text, and start another.
const odd = `'?0 ?'); drop table issues; --`

// TestOddValues checks that issues whose IDs, projects and texts have quotes,
// ?, --, ; and a NUL byte are kept and found whole, also by those IDs, and
// that a NUL byte in a value that the database finds a row by is refused, not
// cut off.
func TestOddValues(t *testing.T) {
	ctx := t.Context()
	s := opened(t)
	project := "p" + odd
	// A NUL travels in a response, which is JSON text.
	open := made("a"+odd, project, odd+"\x00 after", false)
	open.Identifier = "SPA-1" + odd
	closed := made("b", "q", odd+"\x00 after", true)
	kept(t, s, []response.LinearIssue{open, closed}, nil, time.Now())
	got, err := Open(ctx, s, []string{project})
	byID, idErr := These(ctx, s, []string{"a" + odd, "b"})
	if err = errors.Join(err, idErr); err != nil ||
		len(got) != 1 || got[0].ID != "a"+odd ||
		got[0].Title != odd+"\x00 after" || len(byID) != 2 {
		t.Error(got, byID, err)
	}
	// The identifier, which no read finds an issue by, as it is in its column.
	if identifiers := column(t, s, `select identifier from issues
		where id <> 'b'`); !slices.Equal(identifiers, []string{"SPA-1" + odd}) {
		t.Errorf("identifier: %q", identifiers)
	}
	_, openNUL := Open(ctx, s, []string{project + "\x00"})
	_, idNUL := These(ctx, s, []string{"b\x00"})
	if openNUL == nil || idNUL == nil {
		t.Error("a NUL went through:", openNUL, idNUL)
	}
	err = Keep(ctx, s, []response.LinearIssue{made("c\x00", "p", "", false)}, nil,
		time.Now())
	if err == nil {
		t.Error("a NUL was kept")
	}
	all, err := All(ctx, s, []string{project, "q", "p"})
	if err != nil || len(all) != 2 {
		t.Error("written:", all, err)
	}
}
