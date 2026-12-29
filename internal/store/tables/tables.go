// Package tables is the store's only way into the database library, bun. Only
// the store and the storage rooms behind the outside services' front doors use
// it: a room reads its tables in the transaction that the store hands it, and
// builds the writes that the store runs.
package tables

import (
	"context"
	"slices"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/sqlitedialect"
	"github.com/uptrace/bun/schema"
)

// Tx is the transaction that a read runs in.
type Tx struct{ db bun.IDB }

// NewTx returns tx as a Tx.
func NewTx(tx bun.Tx) Tx { return Tx{tx} }

// DB returns what reads inside tx.
func DB(tx Tx) bun.IDB { return tx.db }

// queries builds the statements of a write. It has no database of its own.
var queries = bun.NewDB(nil, sqlitedialect.New())

// Queries builds the statements of a write. It is never connected: Does hands
// them to a write, which the store runs in its own transaction.
func Queries() *bun.DB { return queries }

// Write is statements that the store runs in one transaction with others.
type Write struct{ statements []schema.QueryAppender }

// Does is a write that runs these statements, built with Queries.
func Does(statements ...schema.QueryAppender) Write {
	return Write{statements: slices.Clone(statements)}
}

// Exec runs the statements of writes inside tx, in order.
func Exec(ctx context.Context, tx bun.Tx, writes ...Write) error {
	for _, w := range writes {
		for _, statement := range w.statements {
			if _, err := tx.ExecContext(ctx, "?", statement); err != nil {
				return err
			}
		}
	}
	return nil
}
