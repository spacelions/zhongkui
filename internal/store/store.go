// Package store is zk's own database, which the flows share: what zk follows,
// the issues and pull requests that it has seen and each change of them, which
// background service runs
// and how its last poll of each outside service went. Beside the database lies
// the lock that the service holds as long as it runs. All of zk's SQL is here.
// It asks no service and does not choose what to ask one: a flow
// does that, and hands what to keep to this package, which imports nothing else
// of zk.
//
// The database is one SQLite file, Library/Application Support/zk/zk.db below
// the user's home folder, and only the user can read it. Each write is one
// transaction, so the database has all of it or nothing. Nothing is ever
// cleared out of the issues, the pull requests or the changes. A service's key
// is never stored.
//
// The queries are bun's, on models of the tables. So are the migrations in
// the folder migrations, which make the tables. Before a migration changes a
// database that holds tables already, the database is copied beside itself. A
// database that a newer zk migrated is refused.
package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sync"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/sqlitedialect"
	"github.com/uptrace/bun/schema"
	_ "modernc.org/sqlite" // the driver of the database
)

// Store is zk's database, one file in the user's Library. Use New, then Open;
// the zero value can do nothing. Its copies share one connection.
type Store struct{ *connection }

// connection is the database that a store and its copies share.
type connection struct {
	db   *bun.DB
	home string
	path string
	open bool
}

// New returns the store of the database below home, without opening it.
func New(home string) Store {
	return Store{&connection{home: home}}
}

// queries builds the statements of a write, which the write's transaction
// runs. It has no database of its own.
var queries = bun.NewDB(nil, sqlitedialect.New())

// statement is one statement of a write.
type statement struct {
	text string
	args []any
}

// Queries builds the statements that a write carries for a table that
// another package keeps. It is never connected: Does hands the statement to a
// write, which runs it in its own transaction.
func Queries() *bun.DB { return queries }

// does returns the statement that runs query.
func does(query schema.QueryAppender) statement {
	return statement{"?", []any{query}}
}

// document is a value that the database takes as JSON text.
type document struct{ value any }

// Value returns the text.
func (d document) Value() (driver.Value, error) {
	text, err := json.Marshal(d.value)
	return string(text), err
}

// creating lets one goroutine at a time make the database's file. Closing a
// file drops every lock of fcntl's that the process holds on it, SQLite's too,
// so no goroutine may use the database before the one that made it has closed
// it.
var creating sync.Mutex

// create makes the database in dir when there is none, for the user alone:
// SQLite gives the files that it makes beside a database the database's mode.
// A file that is there already is not opened.
func create(dir string) error {
	creating.Lock()
	defer creating.Unlock()
	file, err := openIn(dir, "zk.db", os.O_CREATE|os.O_EXCL|os.O_RDWR)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return file.Close()
}

// Open opens the database below the store's home, an absolute path, makes it
// when it is missing, and runs the migrations that it has not run. Only the
// user can enter the folder that Open makes, or read the file, whatever the
// folder's mode is. A second zk waits for the first one's write, up to 5
// seconds, and for its migrations, as long as they take, instead of failing.
// Open fails while the store is open; after Close it opens it again.
func (s Store) Open(ctx context.Context) error {
	if s.open {
		return errors.New("zk's database is open already")
	}
	if !filepath.IsAbs(s.home) {
		return errors.New("HOME is not set to an absolute path: zk " +
			"keeps its database in the user's Library")
	}
	dir := folder(s.home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	s.path = filepath.Join(dir, "zk.db")
	// A database that was there already gets its mode before SQLite opens it,
	// so that no file that SQLite makes beside it gets a wider one.
	err := create(dir)
	if err == nil {
		err = os.Chmod(s.path, 0o600)
	}
	if err != nil {
		return s.failed(err)
	}
	address := url.URL{
		Scheme: "file", Path: s.path,
		RawQuery: "_busy_timeout=5000&_txlock=immediate" +
			"&_pragma=synchronous(NORMAL)",
	}
	db, err := sql.Open("sqlite", address.String())
	if err == nil {
		// One connection: a process's writes take turns in Go, not in SQLite.
		db.SetMaxOpenConns(1)
		s.db = bun.NewDB(db, sqlitedialect.New())
		if err = s.migrate(ctx); err != nil {
			err = errors.Join(err, s.Close())
		}
	}
	if err != nil {
		return s.failed(err)
	}
	s.open = true
	return nil
}

// folder returns zk's own folder below home.
func folder(home string) string {
	return filepath.Join(home, "Library", "Application Support", "zk")
}

// Close closes the database.
func (s Store) Close() error {
	s.open = false
	return s.db.Close()
}

// failed adds the database's path to err.
func (s Store) failed(err error) error {
	return fmt.Errorf("zk's database %s: %w", s.path, err)
}

// ended returns why ctx is done, in place of err, when err says that the
// transaction was over: database/sql rolls one back by itself, at any moment,
// once its context is done.
func ended(ctx context.Context, err error) error {
	if errors.Is(err, sql.ErrTxDone) && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// reading runs read inside one read transaction, so a zk that writes meanwhile
// cannot mix two states into what it reads.
func (s Store) reading(
	ctx context.Context, read func(context.Context, bun.Tx) error,
) error {
	err := s.db.RunInTx(ctx, &sql.TxOptions{ReadOnly: true}, read)
	if err != nil {
		return s.failed(ended(ctx, err))
	}
	return nil
}

// write runs all statements, or none.
func (s Store) write(ctx context.Context, statements ...statement) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.failed(err)
	}
	for _, c := range statements {
		if _, err := tx.ExecContext(ctx, c.text, c.args...); err != nil {
			return s.failed(ended(ctx, errors.Join(err, tx.Rollback())))
		}
	}
	if err := tx.Commit(); err != nil {
		return s.failed(ended(ctx, err))
	}
	return nil
}
