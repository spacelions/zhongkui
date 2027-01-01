// Package sqlite implements package daemon's persistence guarantees in the
// row "service" of zk's table state through internal/store. The row holds the
// service's record as JSON text with exactly the keys pid, version and
// started, in that order, as zk has always written it, for example
// {"pid":7,"version":"v1","started":"2026-01-02T03:04:05.000000006+08:00"}.
// It reads and writes no other row. A row that cannot be read fails closed,
// naming it (service record "service": ...). Only cmd/zk/main.go wires this
// store into callers.
package sqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/daemon"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
)

// recordRow is the row of table state that holds the service's record.
const recordRow = "service"

// Store keeps the service's record in the row service of table state via
// Load and Save, and hands poll the service's start time via Started. Use
// New; the zero value can do nothing.
type Store struct{ store store.Store }

// New returns a Store backed by s, which its caller opens before the Store
// is used.
func New(s store.Store) Store {
	return Store{store: s}
}

// recordJSON is the stored form of the record.
type recordJSON struct {
	PID     int       `json:"pid"`
	Version string    `json:"version"`
	Started time.Time `json:"started"`
}

// row maps table state privately behind the store.
type row struct {
	bun.BaseModel `bun:"table:state"`

	Name  string `bun:",pk"`
	Value string
}

// Load reads the row service in one read and rebuilds the record through
// daemon.NewRecord. No row gives the zero Record; a row that cannot be read
// fails closed, naming it.
func (s Store) Load(ctx context.Context) (daemon.Record, error) {
	var rows []row
	err := s.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		return tables.DB(tx).NewSelect().Model(&rows).
			Where("name collate binary = ?", recordRow).Scan(ctx)
	})
	if err != nil || len(rows) == 0 {
		return daemon.Record{}, err
	}
	var kept recordJSON
	if err := json.Unmarshal([]byte(rows[0].Value), &kept); err != nil {
		return daemon.Record{}, fmt.Errorf(
			"service record %q: a stored JSON text: %w", recordRow, err,
		)
	}
	record, err := daemon.NewRecord(kept.PID, kept.Version, kept.Started)
	if err != nil {
		return daemon.Record{}, fmt.Errorf("service record %q: %w",
			recordRow, err)
	}
	return record, nil
}

// Save refuses the zero Record, and otherwise replaces the row service with
// r.
func (s Store) Save(ctx context.Context, r daemon.Record) error {
	if r.IsZero() {
		return fmt.Errorf("%w: empty record", daemon.ErrRecord)
	}
	text, err := json.Marshal(recordJSON{
		PID: r.PID(), Version: r.Version(), Started: r.Started(),
	})
	if err != nil {
		return err
	}
	return s.store.Keep(ctx, tables.Does(tables.Queries().NewInsert().
		Replace().Model(&row{Name: recordRow, Value: string(text)})))
}

// Started returns when the service that runs, or ran last, started, or zero
// when none has: the one piece of the record that poll reads.
func (s Store) Started(ctx context.Context) (time.Time, error) {
	record, err := s.Load(ctx)
	return record.Started(), err
}
