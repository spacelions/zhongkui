// Package store is zk's own database, which the flows share: what zk follows,
// the issues that it has seen, and when a service last answered. All of zk's
// SQL is here. It asks no service and does not choose what to ask one: a flow
// does that, and hands the answers to this package, which imports nothing else
// of zk.
//
// The database is one SQLite file, Library/Application Support/zk/zk.db below
// the user's home folder, and only the user can read it. Each write is one
// transaction, so the database has all of it or nothing. Nothing is ever
// cleared out of the issues. A service's key is never stored.
package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // the driver of the database
)

// schema makes the tables that are missing. A service's answer is kept as one
// JSON text, and has columns beside it only for what a query looks for.
const schema = `
create table if not exists following (
	repository text collate nocase,
	project text,
	name text not null,
	primary key (repository, project)
) strict;
create table if not exists issues (
	id text primary key check (id <> ''),
	identifier text not null collate nocase,
	project text not null,
	closed text not null,
	issue text not null
) strict;
create table if not exists state (
	name text primary key,
	value text not null
) strict`

// Store is zk's database, one file in the user's Library. Use Open; the zero
// value can do nothing.
type Store struct {
	db   *sql.DB
	path string
}

// change is one statement of a write.
type change struct {
	statement string
	args      []any
}

// document is a value that the database takes as JSON text.
type document struct{ value any }

// Value returns the text.
func (d document) Value() (driver.Value, error) {
	text, err := json.Marshal(d.value)
	return string(text), err
}

// Open opens the database below home, an absolute path, and makes it when it
// is missing. Only the user can enter the folder that Open makes, or read the
// file, whatever the folder's mode is. A second zk waits for the first one's
// write, up to 5 seconds, instead of failing.
func Open(ctx context.Context, home string) (Store, error) {
	if !filepath.IsAbs(home) {
		return Store{}, errors.New("HOME is not set to an absolute path: zk " +
			"keeps its database in the user's Library")
	}
	dir := filepath.Join(home, "Library", "Application Support", "zk")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Store{}, err
	}
	s := Store{path: filepath.Join(dir, "zk.db")}
	address := url.URL{
		Scheme: "file", Path: s.path,
		RawQuery: "_busy_timeout=5000&_txlock=immediate",
	}
	db, err := sql.Open("sqlite", address.String())
	if err == nil {
		s.db = db
		if _, err = db.ExecContext(ctx, schema); err == nil {
			err = os.Chmod(s.path, 0o600)
		}
		if err != nil {
			err = errors.Join(err, s.Close())
		}
	}
	if err != nil {
		return Store{}, s.failed(err)
	}
	return s, nil
}

// Close closes the database.
func (s Store) Close() error {
	return s.db.Close()
}

// failed adds the database's path to err.
func (s Store) failed(err error) error {
	return fmt.Errorf("zk's database %s: %w", s.path, err)
}

// read decodes the JSON text that query gives as its only row.
func read[T any](
	ctx context.Context, s Store, query string, args ...any,
) (T, error) {
	var text string
	var value T
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&text)
	if err == nil {
		err = json.Unmarshal([]byte(text), &value)
	}
	if err != nil {
		return value, s.failed(err)
	}
	return value, nil
}

// write makes all changes, or none.
func (s Store) write(ctx context.Context, changes ...change) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.failed(err)
	}
	for _, c := range changes {
		if _, err := tx.ExecContext(ctx, c.statement, c.args...); err != nil {
			return s.failed(errors.Join(err, tx.Rollback()))
		}
	}
	if err := tx.Commit(); err != nil {
		return s.failed(err)
	}
	return nil
}
