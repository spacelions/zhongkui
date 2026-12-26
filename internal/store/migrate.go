package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/uptrace/bun/migrate"
	"golang.org/x/sys/unix"
)

// files holds the migrations, SQL files named by bun's timestamp rule, each
// run in one transaction. A file is never changed once it is merged.
//
//go:embed migrations/*.sql
var files embed.FS

const (
	// lockFile is the file beside the database that a zk locks while it
	// migrates.
	lockFile = "migrate.lock"
	// ran is the table in which bun notes the migrations that ran.
	ran = "bun_migrations"
)

// migrating lets one goroutine at a time hold the lock on lockFile: the
// system's lock belongs to the process, so it does not keep the process's own
// goroutines apart.
var migrating sync.Mutex

// migrate runs the migrations that the database has not run yet, in the order
// of their names, and then puts a database that is not in WAL mode into it. It
// takes the lock only when there is one of these to do.
//
// In WAL mode a reader and the writer do not wait for each other. A power cut
// can then, with synchronous(NORMAL), lose the last writes, but never harms the
// database. The file keeps the mode. Changing it needs the database alone, and
// SQLite does not always wait for that, so only the zk that holds the lock
// changes it.
func (s Store) migrate(ctx context.Context) error {
	known := migrate.NewMigrations()
	var first, mode string
	err := known.Discover(files)
	if err == nil {
		first, err = s.waiting(ctx, known)
	}
	// The connection knows the file's mode once it has read from it, as above.
	if err == nil {
		err = s.db.QueryRowContext(ctx, "pragma journal_mode").Scan(&mode)
	}
	if err != nil || first == "" && mode == "wal" {
		return err
	}
	return s.locked(func() error {
		err := s.run(ctx, known)
		if err == nil {
			_, err = s.db.ExecContext(ctx, "pragma journal_mode = wal")
		}
		return err
	})
}

// waiting returns the name of the first migration among known that has not
// run, or "" when all have. A database that records one that is not among known
// is refused: a newer zk made it. It only reads.
func (s Store) waiting(
	ctx context.Context, known *migrate.Migrations,
) (string, error) {
	tables, err := s.tables(ctx)
	var names []string
	if err == nil && slices.Contains(tables, ran) {
		err = s.db.NewSelect().Table(ran).Column("name").Order("name").
			Scan(ctx, &names)
	}
	if err != nil {
		return "", err
	}
	all := known.Sorted()
	for _, name := range names {
		if !slices.ContainsFunc(all, func(m migrate.Migration) bool {
			return m.Name == name
		}) {
			return "", fmt.Errorf("a newer zk made it, with the migration %s "+
				"that this one does not know: update zk", name)
		}
	}
	for _, m := range all {
		if !slices.Contains(names, m.Name) {
			return m.String(), nil
		}
	}
	return "", nil
}

// locked runs do while zk holds the lock on lockFile, and waits as long as
// another zk holds it. The system drops the lock when the file is closed, and
// so however zk ends.
func (s Store) locked(do func() error) error {
	migrating.Lock()
	defer migrating.Unlock()
	file, err := openLock(filepath.Dir(s.path), lockFile)
	if err != nil {
		return err
	}
	err = unix.FcntlFlock(file.Fd(), unix.F_SETLKW,
		&unix.Flock_t{Type: unix.F_WRLCK})
	if err == nil {
		err = do()
	}
	return errors.Join(err, file.Close())
}

// openLock opens the lock file name in dir, and makes it when it is missing.
// It makes it with O_EXCL: without that, macOS can answer that there is no such
// file when several zk make it at once.
func openLock(dir, name string) (*os.File, error) {
	file, err := openIn(dir, name, os.O_CREATE|os.O_EXCL|os.O_RDWR)
	if errors.Is(err, fs.ErrExist) {
		file, err = openIn(dir, name, os.O_RDWR)
	}
	return file, err
}

// openIn opens the file name in the folder dir, and nothing outside of it. A
// file that it makes is for the user alone.
func openIn(dir, name string, flag int) (*os.File, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	file, err := root.OpenFile(name, flag, 0o600)
	return file, errors.Join(err, root.Close())
}

// run runs the migrations that wait, for a caller that holds the lock. It asks
// again which ones those are: another zk may have run them meanwhile.
func (s Store) run(ctx context.Context, known *migrate.Migrations) error {
	first, err := s.waiting(ctx, known)
	if err != nil || first == "" {
		return err
	}
	// The copy is made first: neither it nor a database that could not be copied
	// gets bun's tables.
	if err := s.copyBefore(ctx, first); err != nil {
		return err
	}
	// A migration is noted once it has run, so one that fails runs again.
	migrator := migrate.NewMigrator(
		s.db, known, migrate.WithMarkAppliedOnSuccess(true),
	)
	err = migrator.Init(ctx)
	if err == nil {
		_, err = migrator.Migrate(ctx)
	}
	return err
}

// tables returns the names of the database's tables.
func (s Store) tables(ctx context.Context) ([]string, error) {
	var names []string
	err := s.db.NewSelect().Table("sqlite_schema").Column("name").
		Where("type = 'table'").Scan(ctx, &names)
	return names, err
}

// copyBefore copies a database that holds tables already, before the
// migration with this name changes it, to the database's path with
// .before-<name> after it. Only the user can read the copy. An older copy of
// the same name is replaced, and only by a whole one.
func (s Store) copyBefore(ctx context.Context, name string) error {
	tables, err := s.tables(ctx)
	// bun's tables and SQLite's own hold nothing of zk's.
	held := slices.ContainsFunc(tables, func(table string) bool {
		return !strings.HasPrefix(table, "bun_") &&
			!strings.HasPrefix(table, "sqlite_")
	})
	if err != nil || !held {
		return err
	}
	target := s.path + ".before-" + name
	part := target + ".part"
	// VACUUM INTO takes an empty file, and keeps its mode. A part that was there
	// already keeps its own through WriteFile, so it is set too.
	err = os.WriteFile(part, nil, 0o600)
	if err == nil {
		err = os.Chmod(part, 0o600)
	}
	if err == nil {
		_, err = s.db.ExecContext(ctx, "vacuum into ?", part)
	}
	if err == nil {
		err = os.Rename(part, target)
	}
	return err
}
