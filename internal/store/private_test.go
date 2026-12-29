package store

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// usualMask sets the umask that a user has by default, under which a file made
// without a mode of its own is one that others can read.
func usualMask(t *testing.T) {
	t.Helper()
	before := syscall.Umask(0o022)
	t.Cleanup(func() { syscall.Umask(before) })
}

// private checks that only the user can read or write the file at path.
func private(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("%s: %v, %v", filepath.Base(path), info, err)
	}
}

// TestPrivateFromTheStart checks that a database, new or there already with a
// wider mode, is the user's alone before Open has finished with it: here Open
// fails on the way, since a folder is where its lock file is to be.
func TestPrivateFromTheStart(t *testing.T) {
	usualMask(t)
	for _, schema := range []string{"", listSchema} {
		home := t.TempDir()
		path := databaseFile(t, home)
		if schema != "" {
			raw(t, path, schema)
			wider(t, path)
		}
		lock := filepath.Join(filepath.Dir(path), lockFile)
		if err := os.Mkdir(lock, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := openAt(t.Context(), home); err == nil {
			t.Fatal("Open worked")
		}
		private(t, path)
	}
}

// wider lets others read the file at path.
func wider(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestPrivateCopy checks that a copy is the user's alone when a part of one
// that others can read was there already.
func TestPrivateCopy(t *testing.T) {
	home := t.TempDir()
	path := databaseFile(t, home)
	raw(t, path, listSchema)
	copied := path + ".before-20261226000001_issues"
	if err := os.WriteFile(copied+".part", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wider(t, copied+".part")
	opened(t, home)
	private(t, copied)
}

// TestSideFiles checks that the files that SQLite makes beside the database
// while it writes are the user's alone.
func TestSideFiles(t *testing.T) {
	usualMask(t)
	home := t.TempDir()
	path := databaseFile(t, home)
	tx, err := opened(t, home).db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.ExecContext(t.Context(),
		`insert into state values ('x', '{}')`)
	if err != nil {
		t.Fatal(err)
	}
	sides, err := filepath.Glob(path + "-*")
	if err != nil || len(sides) == 0 {
		t.Error("no side file:", err)
	}
	for _, side := range sides {
		private(t, side)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
}

// TestNoFolderAccess checks that a folder that zk cannot open is an error, and
// that openIn says when its folder is not there.
func TestNoFolderAccess(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Dir(databaseFile(t, home))
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Error(err)
		}
	})
	if _, err := openAt(t.Context(), home); err == nil {
		t.Error("Open worked")
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := openIn(missing, "f", os.O_RDWR); err == nil {
		t.Error("openIn worked")
	}
}
