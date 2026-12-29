package store

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/store/tables"
)

// Tx is the transaction that a read of the storage rooms runs in.
type Tx = tables.Tx

// Write is what Keep runs in one transaction with other writes, so that they
// are kept together or not at all.
type Write = tables.Write

// Read runs read in one read transaction. Only the storage rooms read
// through it.
func (s Store) Read(
	ctx context.Context, read func(context.Context, Tx) error,
) error {
	return s.reading(ctx, func(ctx context.Context, tx bun.Tx) error {
		return read(ctx, tables.NewTx(tx))
	})
}
