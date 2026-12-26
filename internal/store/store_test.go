package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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

// TestAnswerComesBack checks that each read gives back a kept answer whole.
func TestAnswerComesBack(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	want := answer{Title: "First", Comments: [2]string{"one", "two"}}
	err := s.Follow(ctx, "o/r",
		[]Followed{{Repository: "o/r", Project: "p", Name: "one"}},
		IssueAnswer([]Issue{
			{ID: "a", Identifier: "SPA-1", Project: "p", Answer: want},
		}, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	view, err := ReadView[answer](ctx, s)
	if err != nil || !slices.Equal(view.Issues, []answer{want}) {
		t.Error("ReadView:", view.Issues, err)
	}
	one, err := ReadIssue[answer](ctx, s, "spa-1")
	if err != nil || one.One == nil || one.One.Issue != want {
		t.Error("ReadIssue:", one.One, err)
	}
	open, err := ReadOpenIssues[answer](ctx, s, []string{"p"})
	if err != nil || !slices.Equal(open, []answer{want}) {
		t.Error("ReadOpenIssues:", open, err)
	}
}

// TestBrokenPullRequest checks that a stored pull request that cannot be decoded
// is an error that names the database.
func TestBrokenPullRequest(t *testing.T) {
	s := opened(t, t.TempDir())
	_, err := s.db.ExecContext(t.Context(),
		`insert into pull_requests values ('o/r', 1, '', 'not JSON')`)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = ReadPullRequest[answer, answer](t.Context(), s, "o/r", 1)
	if err == nil || !strings.Contains(err.Error(), s.path) ||
		!strings.Contains(err.Error(), "a stored JSON text") {
		t.Error("ReadPullRequest:", err)
	}
}

// TestWriteAllOrNothing checks that a write that fails halfway, or at its end,
// leaves the database as it was.
func TestWriteAllOrNothing(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	good := Issue{ID: "a", Identifier: "SPA-1"}
	for name, last := range map[string]change{
		"not SQL":         {statement: "nonsense"},
		"not JSON":        {`select ?`, []any{document{func() {}}}},
		"an empty ID":     kept([]Issue{{}}, time.Now())[1],
		"a missing value": {`insert into state values ('x', null)`, nil},
	} {
		all := append(kept([]Issue{good}, time.Now()), last)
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
	all := append(kept([]Issue{good}, time.Now()),
		change{statement: `insert into c values (1)`})
	err = s.write(ctx, all...)
	if err == nil || !strings.Contains(err.Error(), s.path) {
		t.Error("a write that fails at its end:", err)
	}
	view, err := ReadView[answer](ctx, s)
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
	opened(t, home)
	dir := filepath.Join(home, "Library", "Application Support", "zk")
	files, err := filepath.Glob(filepath.Join(dir, "*"))
	info, statErr := os.Stat(dir)
	database := filepath.Join(dir, "zk.db")
	want := []string{filepath.Join(dir, "migrate.lock"), database}
	if err != nil || statErr != nil || info.Mode().Perm() != 0o700 ||
		!slices.Equal(files, want) {
		t.Fatal(files, info, err, statErr)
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
