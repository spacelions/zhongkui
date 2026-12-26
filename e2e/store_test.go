package e2e_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rogpeppe/go-internal/testscript"
	_ "modernc.org/sqlite" // the driver of zk's database
)

// openDatabase opens zk's database at path, where a write waits up to 5 seconds
// for another one, as zk's own does.
func openDatabase(ts *testscript.TestScript, path string) *sql.DB {
	db, err := sql.Open("sqlite", path+"?_busy_timeout=5000")
	ts.Check(err)
	return db
}

// databasePath is where zk's database is for a script whose HOME is
// $WORK/home, in whichever folder the script is.
func databasePath(ts *testscript.TestScript) string {
	return filepath.Join(ts.Getenv("WORK"),
		"home", "Library", "Application Support", "zk", "zk.db")
}

// runSQL is the sql command: sql FILE runs the statements in FILE on zk's
// database below $WORK/home, and makes the database when there is none. A
// script uses it to make the database that an older or a newer zk would.
func runSQL(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) != 1 {
		ts.Fatalf("usage: sql file")
	}
	db := openDatabase(ts, databasePath(ts))
	defer func() { ts.Check(db.Close()) }()
	_, err := db.ExecContext(context.Background(), ts.ReadFile(args[0]))
	ts.Check(err)
}

// printStore is the store command: it prints every row of every table of zk's
// database below $WORK/home, as table: value|value, or nothing when there is
// no database.
func printStore(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) > 0 {
		ts.Fatalf("usage: store")
	}
	// Always set stdout, even to nothing.
	out := ts.Stdout()
	path := databasePath(ts)
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		_, err = io.WriteString(out, "")
		ts.Check(err)
		return
	}
	db := openDatabase(ts, path)
	defer func() { ts.Check(db.Close()) }()
	for _, table := range rows(ts, db,
		"select name from sqlite_schema where type = 'table' order by name") {
		for _, row := range rows(ts, db,
			"select * from "+table+" order by 1, 2") {
			_, err := fmt.Fprintf(out, "%s: %s\n", table, row)
			ts.Check(err)
		}
	}
}

// rows returns each row that query gives, its values joined with |.
func rows(ts *testscript.TestScript, db *sql.DB, query string) []string {
	result, err := db.QueryContext(context.Background(), query)
	ts.Check(err)
	defer func() { ts.Check(result.Close()) }()
	columns, err := result.Columns()
	ts.Check(err)
	var all []string
	for result.Next() {
		values := make([]string, len(columns))
		targets := make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		ts.Check(result.Scan(targets...))
		all = append(all, strings.Join(values, "|"))
	}
	ts.Check(result.Err())
	return all
}
