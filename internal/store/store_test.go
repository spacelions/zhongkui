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

	"github.com/spacelions/zhongkui/internal/store/tables"
)

// openAt returns the store in home, after opening it.
func openAt(ctx context.Context, home string) (Store, error) {
	s := New(home)
	return s, s.Open(ctx)
}

// opened returns the store in home, open.
func opened(t *testing.T, home string) Store {
	t.Helper()
	s, err := openAt(t.Context(), home)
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

// readOpenIssues returns the open issues of projects.
func readOpenIssues(
	ctx context.Context, s Store, projects []string,
) ([]answer, error) {
	var issues []answer
	err := s.Read(ctx, func(ctx context.Context, tx Tx) error {
		var err error
		issues, err = openIssues[answer](ctx, tables.DB(tx), projects)
		return err
	})
	return issues, err
}

// view is the state, and the open issues of the followed projects.
type view struct {
	State
	Issues []answer
}

// readView reads the state, then the open issues of the followed projects.
func readView(ctx context.Context, s Store) (view, error) {
	state, err := ReadState(ctx, s)
	if err != nil {
		return view{}, err
	}
	issues, err := readOpenIssues(ctx, s, state.Projects())
	return view{State: state, Issues: issues}, err
}

// TestAnswerComesBack checks that a read gives back what was kept, whole.
func TestAnswerComesBack(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	want := answer{Title: "First", Comments: [2]string{"one", "two"}}
	err := s.Follow(ctx, "o/r",
		[]Followed{{Repository: "o/r", Project: "p", Name: "one"}})
	if err == nil {
		err = s.Keep(ctx, IssueWrite([]Issue{
			{ID: "a", Identifier: "SPA-1", Project: "p", Answer: want},
		}))
	}
	if err != nil {
		t.Fatal(err)
	}
	view, err := readView(ctx, s)
	if err != nil || !slices.Equal(view.Issues, []answer{want}) {
		t.Error("read:", view.Issues, err)
	}
}

// TestFollowedOnce checks that the state names each followed project once,
// and each followed repository once whatever its case, both sorted.
func TestFollowedOnce(t *testing.T) {
	var none State
	if len(none.Projects()) != 0 || len(none.Repositories()) != 0 {
		t.Error("nothing followed:", none.Projects(), none.Repositories())
	}
	state := State{Following: []Followed{
		{Repository: "o/s", Project: "q"},
		{Repository: "o/s", Project: "p"},
		{Repository: "o/r", Project: "p"},
		{Repository: "O/R", Project: "q"},
	}}
	if got := state.Projects(); !slices.Equal(got, []string{"p", "q"}) {
		t.Error("Projects:", got)
	}
	if got := state.Repositories(); !slices.Equal(got, []string{"O/R", "o/s"}) {
		t.Error("Repositories:", got)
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
	good := IssueWrite([]Issue{{ID: "a", Identifier: "SPA-1"}})
	raw := func(query string, args ...any) Write {
		return tables.Does(tables.Queries().NewRaw(query, args...))
	}
	for name, last := range map[string]Write{
		"not SQL":         raw("nonsense"),
		"not JSON":        raw(`select ?`, document{func() {}}),
		"an empty ID":     IssueWrite([]Issue{{}}),
		"a missing value": raw(`insert into state values ('x', null)`),
	} {
		if err := s.Keep(ctx, good, rowWrite(serviceRow, Service{}), last); err == nil {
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
	err = s.Keep(ctx, good, rowWrite(serviceRow, Service{}),
		raw(`insert into c values (1)`))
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
		wantCancelled(t, s, s.Keep(ctx,
			tables.Does(tables.Queries().NewRaw("select 1"))))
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
		_, err := openAt(t.Context(), bad)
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
		if _, err := openAt(t.Context(), bad); err == nil {
			t.Errorf("Open(%q) worked", bad)
		}
	}
	_, err = openAt(t.Context(), home)
	if err == nil || !strings.Contains(err.Error(), database) {
		t.Errorf("a damaged database: %v", err)
	}
}

// TestOpenOnce checks that a store that is open cannot be opened again, that
// one that was closed opens again, and that its copies share it.
func TestOpenOnce(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	copied := s
	err := copied.Open(ctx)
	if err == nil || err.Error() != "zk's database is open already" {
		t.Error("a second Open:", err)
	}
	if err := copied.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadState(ctx, s); err == nil {
		t.Error("a closed copy still reads")
	}
	if err := s.Open(ctx); err != nil {
		t.Fatal("Open after Close:", err)
	}
	if _, err := ReadState(ctx, copied); err != nil {
		t.Error("a copy of the open store:", err)
	}
}
