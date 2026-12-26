package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/uptrace/bun/migrate"
)

// files holds the migrations, SQL files named by bun's timestamp rule, each
// run in one transaction. A file is never changed once it is merged.
//
//go:embed migrations/*.sql
var files embed.FS

const (
	// lockWait is how long zk waits for another zk that is migrating, and
	// lockPause how long it waits before it looks again.
	lockWait  = 10 * time.Second
	lockPause = 50 * time.Millisecond
	// ran is the table in which bun notes the migrations that ran.
	ran = "bun_migrations"
)

// migrate runs the migrations that the database has not run yet, in the order
// of their names. A database that records a migration that zk does not know
// is refused, and nothing is written to it.
func (s Store) migrate(ctx context.Context) error {
	known := migrate.NewMigrations()
	err := errors.Join(known.Discover(files), s.refuseNewer(ctx, known))
	if err != nil {
		return err
	}
	// A migration is noted once it has run, so one that fails runs again.
	migrator := migrate.NewMigrator(
		s.db, known, migrate.WithMarkAppliedOnSuccess(true),
	)
	waiting, err := unapplied(ctx, migrator)
	if err != nil || len(waiting) == 0 {
		return err
	}
	if err := lock(ctx, migrator); err != nil {
		return err
	}
	err = s.run(ctx, migrator)
	// Also after Ctrl-C: a lock that stays would stop every later zk.
	return errors.Join(err, migrator.Unlock(context.WithoutCancel(ctx)))
}

// run runs the migrations that wait, for a caller that holds bun's lock. It
// asks again which ones those are: another zk may have run them meanwhile.
func (s Store) run(ctx context.Context, migrator *migrate.Migrator) error {
	waiting, err := unapplied(ctx, migrator)
	if err != nil || len(waiting) == 0 {
		return err
	}
	if err := s.copyBefore(ctx, waiting[0].String()); err != nil {
		return err
	}
	_, err = migrator.Migrate(ctx)
	return err
}

// unapplied returns the migrations that have not run, after making bun's
// tables when they are missing.
func unapplied(
	ctx context.Context, migrator *migrate.Migrator,
) (migrate.MigrationSlice, error) {
	var all migrate.MigrationSlice
	err := migrator.Init(ctx)
	if err == nil {
		all, err = migrator.MigrationsWithStatus(ctx)
	}
	return all.Unapplied(), err
}

// lock takes bun's lock, and waits while another zk holds it.
func lock(ctx context.Context, migrator *migrate.Migrator) error {
	ctx, cancel := context.WithTimeout(ctx, lockWait)
	defer cancel()
	for {
		err := migrator.Lock(ctx)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w; when no other zk is running, one was "+
				"stopped while it changed the database: delete the rows of "+
				"its table bun_migration_locks", err)
		case <-time.After(lockPause):
		}
	}
}

// tables returns the names of the database's tables.
func (s Store) tables(ctx context.Context) ([]string, error) {
	var names []string
	err := s.db.NewSelect().Table("sqlite_schema").Column("name").
		Where("type = 'table'").Scan(ctx, &names)
	return names, err
}

// refuseNewer returns an error when the database records a migration that is
// not among known: a newer zk made it. It only reads.
func (s Store) refuseNewer(
	ctx context.Context, known *migrate.Migrations,
) error {
	tables, err := s.tables(ctx)
	if err != nil || !slices.Contains(tables, ran) {
		return err
	}
	var names []string
	err = s.db.NewSelect().Table(ran).Column("name").Order("name").
		Scan(ctx, &names)
	all := known.Sorted()
	for _, name := range names {
		if !slices.ContainsFunc(all, func(m migrate.Migration) bool {
			return m.Name == name
		}) {
			return fmt.Errorf("a newer zk made it, with the migration %s "+
				"that this one does not know: update zk", name)
		}
	}
	return err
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
	// VACUUM INTO takes an empty file, and keeps its mode.
	err = os.WriteFile(part, nil, 0o600)
	if err == nil {
		_, err = s.db.ExecContext(ctx, "vacuum into ?", part)
	}
	if err == nil {
		err = os.Rename(part, target)
	}
	return err
}
