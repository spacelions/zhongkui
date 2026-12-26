package service

import (
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// column returns the one column of what query selects from the database in
// home.
func column(t *testing.T, home, query string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(home, "Library",
		"Application Support", "zk", "zk.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	rows, err := db.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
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

// logged writes a log of size bytes, and returns its path and the file, open
// for appending as launchd opens standard error.
func logged(t *testing.T, size int) (string, *os.File) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "service.log")
	err := os.WriteFile(path, []byte(strings.Repeat("x", size)), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	return path, appending(t, path)
}

// appending opens the file at path for appending.
func appending(t *testing.T, path string) *os.File {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := file.Close(); err != nil {
			t.Error(err)
		}
	})
	return file
}

// TestPutAside checks that a log past 10 MB that is standard error takes the
// place of the older one, and that the new one is the user's alone.
func TestPutAside(t *testing.T) {
	path, stderr := logged(t, logLimit+1)
	if err := os.WriteFile(path+".1", []byte("older"), 0o600); err != nil {
		t.Fatal(err)
	}
	fresh, err := putAside(stderr, path)
	if err != nil || fresh == nil {
		t.Fatal(fresh, err)
	}
	_, err = fresh.WriteString("new\n")
	if err == nil {
		err = fresh.Close()
	}
	text, readErr := os.ReadFile(path)
	info, statErr := os.Stat(path)
	older, olderErr := os.Stat(path + ".1")
	if err != nil || readErr != nil || statErr != nil || olderErr != nil ||
		string(text) != "new\n" || info.Mode().Perm() != 0o600 ||
		older.Size() != logLimit+1 {
		t.Error(string(text), info, older, err, readErr, statErr, olderErr)
	}
}

// TestLogStays checks when the log is left as it is.
func TestLogStays(t *testing.T) {
	small, smallFile := logged(t, logLimit)
	big, _ := logged(t, logLimit+1)
	_, other := logged(t, 0)
	for name, c := range map[string]struct {
		stderr io.Writer
		path   string
	}{
		"at the limit":          {smallFile, small},
		"not standard error":    {other, big},
		"not a file":            {io.Discard, big},
		"no log":                {other, filepath.Join(t.TempDir(), "service.log")},
		"no folder for the log": {other, "/none/at/all/service.log"},
	} {
		fresh, err := putAside(c.stderr, c.path)
		if err != nil || fresh != nil {
			t.Error(name, fresh, err)
		}
	}
	left, err := filepath.Glob(filepath.Join(filepath.Dir(big), "*"))
	if err != nil || !slices.Equal(left, []string{big}) {
		t.Error(left, err)
	}
}

// TestLogUnusable checks the errors of a log that cannot be looked at or put
// aside, and that they end the service.
func TestLogUnusable(t *testing.T) {
	file, other := logged(t, 0)
	if _, err := putAside(other, filepath.Join(file, "service.log")); err == nil {
		t.Error("a folder that is a file")
	}
	shut := filepath.Join(t.TempDir(), "shut")
	if err := os.Mkdir(shut, 0o400); err != nil {
		t.Fatal(err)
	}
	if _, err := putAside(other, filepath.Join(shut, "service.log")); err == nil {
		t.Error("a folder that cannot be searched")
	}
	big, stderr := logged(t, logLimit+1)
	if err := os.MkdirAll(filepath.Join(big+".1", "in"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := putAside(stderr, big); err == nil {
		t.Error("renamed over a folder that is not empty")
	}
	home := t.TempDir()
	logs := filepath.Join(home, "Library", "Logs")
	err := os.MkdirAll(logs, 0o700)
	if err == nil {
		err = os.WriteFile(filepath.Join(logs, "zk"), nil, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	err = New(Options{Home: home}).Run(t.Context(), other)
	if err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Error(err)
	}
}

// TestLogNeedsLock checks that a service that does not get the lock leaves the
// log, which is another's, as it is.
func TestLogNeedsLock(t *testing.T) {
	home := t.TempDir()
	apply(t, home) // makes the database's folder
	path := filepath.Join(home, "Library", "Logs", "zk", "service.log")
	err := os.MkdirAll(filepath.Dir(path), 0o700)
	if err == nil {
		err = os.WriteFile(path, make([]byte, logLimit+1), 0o600)
	}
	if err == nil {
		err = os.Mkdir(filepath.Join(home, "Library",
			"Application Support", "zk", "service.lock"), 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	err = New(Options{Home: home}).Run(t.Context(), appending(t, path))
	_, statErr := os.Stat(path + ".1")
	if err == nil || !errors.Is(statErr, os.ErrNotExist) {
		t.Error(err, statErr)
	}
}

// TestLogsToNewFile checks that a service whose log it puts aside logs to the
// new one.
func TestLogsToNewFile(t *testing.T) {
	home := t.TempDir()
	apply(t, home, `drop table state`)
	path := filepath.Join(home, "Library", "Logs", "zk", "service.log")
	err := os.MkdirAll(filepath.Dir(path), 0o700)
	if err == nil {
		err = os.WriteFile(path, make([]byte, logLimit+1), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	// The database takes no write, so the service logs that and ends.
	err = New(Options{Home: home}).Run(t.Context(), appending(t, path))
	text, readErr := os.ReadFile(path)
	if err == nil || readErr != nil || len(text) > 1000 ||
		!strings.Contains(string(text), "zk's database failed") {
		t.Error(len(text), err, readErr)
	}
}
