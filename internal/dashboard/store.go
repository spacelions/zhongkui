package dashboard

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

// viewQuery reads all that the list is made of in one statement, so a zk that
// writes meanwhile cannot mix two states. A list inside the text needs its
// json, or it comes as a string.
const viewQuery = `
select json_object(
	'following', json((
		select json_group_array(json_object(
			'repository', repository, 'project', project, 'name', name
		) order by repository, name) from following)),
	'linear', json((select value from state where name = 'linear')),
	'issues', json((
		select json_group_array(json(issue)) from issues
		where closed = '' and project in (select project from following))))`

// issueQuery reads one issue by the ID that people use, and the time that is
// printed with it, also in one statement.
const issueQuery = `
select json_object(
	'linear', json((select value from state where name = 'linear')),
	'one', json_object('issue', json(issue), 'left', case
		when closed <> '' then closed
		when project in (select project from following) then ''
		else 'not followed' end))
from issues where identifier = ?`

// openQuery reads the stored open issues of the projects in a JSON list, the
// projects that zk does not follow yet included.
const openQuery = `
select json_group_array(json(issue)) from issues
where closed = '' and project in (select value from json_each(?))`

// store is zk's database, one file in the user's Library.
type store struct {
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

// open opens the database below home, and makes it when it is missing. Only
// the user can enter its folder. A second zk waits for the first one's write,
// up to 5 seconds, instead of failing.
func open(ctx context.Context, home string) (store, error) {
	if home == "" {
		return store{}, errors.New("HOME is not set: zk keeps its database " +
			"in the user's Library")
	}
	dir := filepath.Join(home, "Library", "Application Support", "zk")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return store{}, err
	}
	s := store{path: filepath.Join(dir, "zk.db")}
	address := url.URL{
		Scheme: "file", Path: s.path,
		RawQuery: "_busy_timeout=5000&_txlock=immediate",
	}
	db, err := sql.Open("sqlite", address.String())
	if err == nil {
		s.db = db
		if _, err = db.ExecContext(ctx, schema); err != nil {
			err = errors.Join(err, s.close())
		}
	}
	if err != nil {
		return store{}, s.failed(err)
	}
	return s, nil
}

// close closes the database.
func (s store) close() error {
	return s.db.Close()
}

// failed adds the database's path to err.
func (s store) failed(err error) error {
	return fmt.Errorf("zk's database %s: %w", s.path, err)
}

// read decodes the JSON text that query gives as its only row.
func read[T any](
	ctx context.Context, s store, query string, args ...any,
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
func (s store) write(ctx context.Context, changes ...change) error {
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
