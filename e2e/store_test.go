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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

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
// no database. store wait REGEXP... first waits, up to a minute, until what it
// prints matches each expression, in which ^ and $ match at the ends of lines.
func printStore(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) == 1 || len(args) > 1 && args[0] != "wait" {
		ts.Fatalf("usage: store [wait regexp...]")
	}
	var wanted []*regexp.Regexp
	for _, arg := range args[min(1, len(args)):] {
		expression, err := regexp.Compile("(?m)" + arg)
		ts.Check(err)
		wanted = append(wanted, expression)
	}
	text := dumpStore(ts)
	deadline := time.Now().Add(time.Minute)
	for slices.ContainsFunc(wanted, func(r *regexp.Regexp) bool {
		return !r.MatchString(text)
	}) {
		if time.Now().After(deadline) {
			ts.Fatalf("the store did not come to match %q:\n%s", args[1:], text)
		}
		<-time.After(10 * time.Millisecond)
		text = dumpStore(ts)
	}
	// Always set stdout, even to nothing.
	_, err := io.WriteString(ts.Stdout(), text)
	ts.Check(err)
}

// dumpStore returns what store prints.
func dumpStore(ts *testscript.TestScript) string {
	path := databasePath(ts)
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	db := openDatabase(ts, path)
	defer func() { ts.Check(db.Close()) }()
	var text strings.Builder
	for _, table := range rows(ts, db,
		"select name from sqlite_schema where type = 'table' order by name") {
		for _, row := range rows(ts, db,
			"select * from "+table+" order by 1, 2") {
			_, err := fmt.Fprintf(&text, "%s: %s\n", table, row)
			ts.Check(err)
		}
	}
	return text.String()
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

// logPath is where zk's background service logs for a script whose HOME is
// $WORK/home.
func logPath(ts *testscript.TestScript) string {
	return filepath.Join(ts.Getenv("WORK"),
		"home", "Library", "Logs", "zk", "service.log")
}

// waitLog is the waitlog command: waitlog MIN_COUNT REGEXP waits, up to a
// minute, until the service log below $WORK/home matches REGEXP at least
// MIN_COUNT times, and writes the log to stdout.
func waitLog(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) != 2 {
		ts.Fatalf("usage: waitlog min-count regexp")
	}
	want, err := strconv.Atoi(args[0])
	ts.Check(err)
	if want < 1 {
		ts.Fatalf("waitlog min-count must be positive, got %d", want)
	}
	pattern, err := regexp.Compile("(?m)" + args[1])
	ts.Check(err)
	path := logPath(ts)
	deadline := time.Now().Add(time.Minute)
	var text string
	for {
		data, readErr := os.ReadFile(path)
		if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
			ts.Check(readErr)
		}
		text = string(data)
		if len(pattern.FindAllStringIndex(text, -1)) >= want {
			break
		}
		if time.Now().After(deadline) {
			ts.Fatalf("service.log did not match %q %d times:\n%s",
				args[1], want, text)
		}
		<-time.After(10 * time.Millisecond)
	}
	_, err = io.WriteString(ts.Stdout(), text)
	ts.Check(err)
}
