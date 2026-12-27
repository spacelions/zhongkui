package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uptrace/bun"
)

// opened returns the store in home.
func opened(t *testing.T, home string) Store {
	t.Helper()
	s, err := Open(t.Context(), home)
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

// answer stands for what a service answered about an issue: what a read
// decodes into.
type answer struct {
	Title    string    `json:"title"`
	Comments [2]string `json:"comments"`
}

// readView returns the state and the open issues that ReadList gives.
func readView(ctx context.Context, s Store) (View[answer], error) {
	view, _, err := ReadList[answer, answer](ctx, s)
	return view, err
}

// TestAnswerComesBack checks that each read gives back a kept answer whole.
func TestAnswerComesBack(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	want := answer{Title: "First", Comments: [2]string{"one", "two"}}
	err := s.Follow(ctx, "o/r",
		[]Followed{{Repository: "o/r", Project: "p", Name: "one"}})
	if err == nil {
		err = s.KeepLook(ctx, Linear, Look{}, IssueAnswer([]Issue{
			{ID: "a", Identifier: "SPA-1", Project: "p", Answer: want},
		}))
	}
	if err != nil {
		t.Fatal(err)
	}
	view, err := readView(ctx, s)
	if err != nil || !slices.Equal(view.Issues, []answer{want}) {
		t.Error("ReadList:", view.Issues, err)
	}
	open, err := ReadOpenIssues[answer](ctx, s, []string{"p"})
	if err != nil || !slices.Equal(open, []answer{want}) {
		t.Error("ReadOpenIssues:", open, err)
	}
}

// TestReadIssuesByIdentifier checks case-insensitive lookup within followed
// projects, covering empty, missing, unique, closed, unfollowed, multi-repo
// shared project, ambiguous and corrupt rows.
func TestReadIssuesByIdentifier(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	one := answer{Title: "One"}
	two := answer{Title: "Two"}
	closed := answer{Title: "Closed"}
	unfollowed := answer{Title: "Unfollowed"}
	err := errors.Join(
		s.Follow(ctx, "o/r1", []Followed{
			{Repository: "o/r1", Project: "p1", Name: "one"},
			{Repository: "o/r1", Project: "p2", Name: "two"},
		}),
		s.Follow(ctx, "o/r2", []Followed{
			{Repository: "o/r2", Project: "p1", Name: "one"},
		}),
		s.KeepLook(ctx, Linear, Look{}, IssueAnswer([]Issue{
			{ID: "i1", Identifier: "SPA-1", Project: "p1", Answer: one},
			{
				ID: "i2", Identifier: "SPA-2", Project: "p1",
				Closed: "finished", Answer: closed,
			},
			{ID: "i3", Identifier: "SPA-3", Project: "p1", Answer: one},
			{ID: "i4", Identifier: "SPA-3", Project: "p2", Answer: two},
			{
				ID: "i5", Identifier: "SPA-9", Project: "p9",
				Answer: unfollowed,
			},
		})),
	)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ReadIssuesByIdentifier[answer](ctx, s, ""); err != nil ||
		got != nil {
		t.Errorf("empty identifier = %v, %v", got, err)
	}
	if got, err := ReadIssuesByIdentifier[answer](ctx, s, "SPA-404"); err !=
		nil || len(got) != 0 {
		t.Errorf("missing identifier = %v, %v", got, err)
	}
	if got, err := ReadIssuesByIdentifier[answer](ctx, s, "SPA-9"); err != nil ||
		len(got) != 0 {
		t.Errorf("unfollowed project = %v, %v", got, err)
	}
	if got, err := ReadIssuesByIdentifier[answer](ctx, s, "spa-1"); err != nil ||
		!slices.Equal(got, []answer{one}) {
		t.Errorf("case-insensitive unique = %v, %v", got, err)
	}
	if got, err := ReadIssuesByIdentifier[answer](ctx, s, "SPA-2"); err != nil ||
		!slices.Equal(got, []answer{closed}) {
		t.Errorf("closed issue = %v, %v", got, err)
	}
	if got, err := ReadIssuesByIdentifier[answer](ctx, s, "SPA-3"); err != nil ||
		!slices.Equal(got, []answer{one, two}) {
		t.Errorf("ambiguous = %v, %v", got, err)
	}
	_, err = s.db.ExecContext(ctx,
		`insert into issues values ('bad', 'SPA-BAD', 'p1', '', 'not JSON')`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ReadIssuesByIdentifier[answer](ctx, s, "SPA-BAD")
	if err == nil || !strings.Contains(err.Error(), s.path) ||
		!strings.Contains(err.Error(), "a stored JSON text") {
		t.Errorf("broken JSON = %v", err)
	}
}

// TestBrokenPullRequest checks that a stored pull request that cannot be
// decoded is an error that names the database.
func TestBrokenPullRequest(t *testing.T) {
	s := opened(t, t.TempDir())
	_, err := s.db.ExecContext(t.Context(),
		`insert into pull_requests values ('o/r', 1, '', 'not JSON')`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ReadOpenPullRequests[answer](t.Context(), s, []string{"o/r"})
	if err == nil || !strings.Contains(err.Error(), s.path) ||
		!strings.Contains(err.Error(), "a stored JSON text") {
		t.Error("ReadOpenPullRequests:", err)
	}
}

// TestWriteAllOrNothing checks that a write that fails halfway, or at its end,
// leaves the database as it was.
func TestWriteAllOrNothing(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	good := Issue{ID: "a", Identifier: "SPA-1"}
	for name, last := range map[string]statement{
		"not SQL":         {text: "nonsense"},
		"not JSON":        {`select ?`, []any{document{func() {}}}},
		"an empty ID":     kept([]Issue{{}})[0],
		"a missing value": {`insert into state values ('x', null)`, nil},
	} {
		all := append(kept([]Issue{good}), rowStatement(Linear, Look{}), last)
		if err := s.write(ctx, all...); err == nil {
			t.Error(name, "went through")
		}
	}
	// A constraint that is checked only when the transaction ends.
	s.db.SetMaxOpenConns(1)
	_, err := s.db.ExecContext(ctx, `pragma foreign_keys = on;
		create table p (id integer primary key);
		create table c (p references p deferrable initially deferred)`)
	if err != nil {
		t.Fatal(err)
	}
	all := append(kept([]Issue{good}), rowStatement(Linear, Look{}),
		statement{text: `insert into c values (1)`})
	err = s.write(ctx, all...)
	if err == nil || !strings.Contains(err.Error(), s.path) {
		t.Error("a write that fails at its end:", err)
	}
	view, err := readView(ctx, s)
	var rows int
	scanned := s.db.QueryRowContext(ctx,
		`select (select count(*) from issues) + (select count(*) from state)`,
	).Scan(&rows)
	if err != nil || scanned != nil || rows != 0 {
		t.Error("a part was written:", rows, view, err, scanned)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	err = s.Unfollow(canceled, "x")
	if !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

// wantCancelled checks that err says that the context was canceled, and not
// that the transaction was done, and names the database.
func wantCancelled(t *testing.T, s Store, err error) {
	t.Helper()
	if !errors.Is(err, context.Canceled) || errors.Is(err, sql.ErrTxDone) ||
		!strings.Contains(err.Error(), s.path) {
		t.Error(err)
	}
}

// TestReadCancelled checks a read whose context ends after its last query, and
// whose transaction is rolled back before it can be committed.
func TestReadCancelled(t *testing.T) {
	s := opened(t, t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	err := s.reading(ctx, func(_ context.Context, tx bun.Tx) error {
		cancel()
		// database/sql rolls back on a goroutine of its own.
		for {
			_, err := tx.Tx.ExecContext(t.Context(), "select 1")
			if errors.Is(err, sql.ErrTxDone) {
				return nil
			}
		}
	})
	wantCancelled(t, s, err)
}

// before is a bun.QueryHook that calls do before a query that starts with word.
type before struct {
	word string
	do   func()
}

func (b before) BeforeQuery(
	ctx context.Context, query *bun.QueryEvent,
) context.Context {
	if query.Operation() == b.word {
		b.do()
	}
	return ctx
}

func (before) AfterQuery(context.Context, *bun.QueryEvent) {}

// TestWriteCancelled checks a write whose context ends, and whose transaction
// is rolled back, before a statement of it or before it is committed.
func TestWriteCancelled(t *testing.T) {
	for _, word := range []string{"select", "COMMIT"} {
		s := opened(t, t.TempDir())
		ctx, cancel := context.WithCancel(t.Context())
		s.db = s.db.WithQueryHook(before{word, func() {
			cancel()
			// The transaction holds the only connection until it is rolled
			// back.
			conn, err := s.db.Conn(t.Context())
			if err == nil {
				err = conn.Close()
			}
			if err != nil {
				t.Error(err)
			}
		}})
		wantCancelled(t, s, s.write(ctx, statement{text: "select 1"}))
	}
}

// TestOpenPrivate checks that only the user can read the database, also in a
// folder that was there before and is open to all, and that a home that is not
// an absolute path is refused like an empty one.
func TestOpenPrivate(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "Library", "Application Support", "zk")
	// Chmod, since the umask may take bits from what MkdirAll makes.
	err := errors.Join(os.MkdirAll(dir, 0o755), os.Chmod(dir, 0o755))
	if err != nil {
		t.Fatal(err)
	}
	opened(t, home)
	info, err := os.Stat(filepath.Join(dir, "zk.db"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Error("the database:", info.Mode(), err)
	}
	t.Chdir(t.TempDir())
	for _, bad := range []string{"", "localhost"} {
		_, err := Open(t.Context(), bad)
		if err == nil || !strings.HasPrefix(err.Error(), "HOME is not set") {
			t.Errorf("Open(%q): %v", bad, err)
		}
	}
}

// TestOpen checks that a home folder whose name has ? and # is taken as it is,
// that only the user can enter zk's folder, and that a database that is
// damaged, or cannot be made, is an error.
func TestOpen(t *testing.T) {
	home := filepath.Join(t.TempDir(), "a?b#c%20d")
	s := opened(t, home)
	dir := filepath.Join(home, "Library", "Application Support", "zk")
	// The Open that turns WAL on makes its files at the next read.
	if _, err := ReadState(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "*"))
	info, statErr := os.Stat(dir)
	database := filepath.Join(dir, "zk.db")
	// The last two are the files that WAL mode keeps beside an open database.
	want := []string{
		filepath.Join(dir, "migrate.lock"), database,
		database + "-shm", database + "-wal",
	}
	if err != nil || statErr != nil || info.Mode().Perm() != 0o700 ||
		!slices.Equal(files, want) {
		t.Fatal(files, info, err, statErr)
	}
	// Closing it takes those two away: what they hold would hide the damage.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	damaged := []byte(strings.Repeat("no database ", 200))
	if err := os.WriteFile(database, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	locked := t.TempDir()
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{home, database, locked} {
		if _, err := Open(t.Context(), bad); err == nil {
			t.Errorf("Open(%q) worked", bad)
		}
	}
	_, err = Open(t.Context(), home)
	if err == nil || !strings.Contains(err.Error(), database) {
		t.Errorf("a damaged database: %v", err)
	}
}
