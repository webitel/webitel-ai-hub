package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/webitel/webitel-go-kit/infra/pgw"
)

// withinTx commits when fn returns nil and rolls back otherwise. The rollback
// also runs for a canceled request, so the connection returns to the pool clean.
func withinTx(ctx context.Context, pool *pgw.Pool, fn func(tx pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}

	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	if err := fn(tx); err != nil {
		return err
	}

	return tx.Commit(ctx)
}
