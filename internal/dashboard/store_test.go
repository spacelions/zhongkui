package dashboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/testutil"
)

// TestMain puts the fake security first on PATH before any test runs, so none
// can read the machine's own keys.
func TestMain(m *testing.M) {
	os.Exit(testutil.RunWithFakeSecurity(m))
}

// opened returns the store in home.
func opened(t *testing.T, home string) store {
	t.Helper()
	s, err := open(t.Context(), home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

// TestWriteAllOrNothing checks that a write that fails halfway, or at its end,
// leaves the database as it was.
func TestWriteAllOrNothing(t *testing.T) {
	ctx := t.Context()
	s := opened(t, t.TempDir())
	good := linear.Issue{ID: "a", Identifier: "SPA-1"}
	for name, last := range map[string]change{
		"not SQL":         {statement: "nonsense"},
		"not JSON":        {`select ?`, []any{document{func() {}}}},
		"an empty ID":     kept([]linear.Issue{{}}, time.Now())[1],
		"a missing value": {`insert into state values ('x', null)`, nil},
	} {
		all := append(kept([]linear.Issue{good}, time.Now()), last)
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
	all := append(kept([]linear.Issue{good}, time.Now()),
		change{statement: `insert into c values (1)`})
	err = s.write(ctx, all...)
	if err == nil || !strings.Contains(err.Error(), s.path) {
		t.Error("a write that fails at its end:", err)
	}
	view, err := read[View](ctx, s, viewQuery)
	var rows int
	scanned := s.db.QueryRowContext(ctx,
		`select (select count(*) from issues) + (select count(*) from state)`,
	).Scan(&rows)
	if err != nil || scanned != nil || rows != 0 {
		t.Error("a part was written:", rows, view, err, scanned)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	err = s.write(canceled, unfollow("x"))
	if !errors.Is(err, context.Canceled) {
		t.Error(err)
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
	want := []string{filepath.Join(dir, "zk.db")}
	if err != nil || statErr != nil || info.Mode().Perm() != 0o700 ||
		!slices.Equal(files, want) {
		t.Fatal(files, info, err, statErr)
	}
	damaged := []byte(strings.Repeat("no database ", 200))
	if err := os.WriteFile(files[0], damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	locked := t.TempDir()
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{home, files[0], locked, ""} {
		if _, err := open(t.Context(), bad); err == nil {
			t.Errorf("open(%q) worked", bad)
		}
	}
	_, err = open(t.Context(), home)
	if err == nil || !strings.Contains(err.Error(), files[0]) {
		t.Errorf("a damaged database: %v", err)
	}
}
