package storage

import (
	"context"
	"database/sql"
)

// writeTx runs fn inside a transaction on the writer pool, committing if it
// returns nil and rolling back otherwise.
//
// This is the only place in the package that begins a transaction, which is the
// point: `defer tx.Rollback()` appears once, and a repository method cannot
// forget it because no repository method calls BeginTx. Rollback after a
// successful Commit is a no-op, so the deferred call is safe on every path.
//
// A read-then-write sequence belongs in here too, not split across the reader
// and writer pools — the transaction is what makes the read and the write see
// the same state.
func (db *DB) writeTx(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	tx, err := db.writer.BeginTx(ctx, nil)
	if err != nil {
		return translate(err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op once the transaction has committed

	if err := fn(ctx, tx); err != nil {
		return translate(err)
	}
	return translate(tx.Commit())
}
