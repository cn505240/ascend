package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cn505240/ascend/internal/store/db"
)

// Store wraps the connection pool and runs queries inside transactions.
type Store struct {
	pool *pgxpool.Pool
}

// New returns a Store over pool.
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Pool exposes the underlying pool, e.g. for health checks.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

type txKey struct{}

// Q returns queries for ctx: inside WithTx they run in that transaction (so they see its
// uncommitted writes), otherwise on the pool.
func (s *Store) Q(ctx context.Context) *db.Queries {
	if tx, ok := ctx.Value(txKey{}).(pgx.Tx); ok {
		return db.New(tx)
	}
	return db.New(s.pool)
}

// InTx runs fn in a transaction, committing if it returns nil and rolling back otherwise.
// Inside WithTx it runs in a savepoint of the outer transaction instead, so the outer caller
// decides whether everything commits.
func (s *Store) InTx(ctx context.Context, fn func(q *db.Queries) error) error {
	return s.WithTx(ctx, func(_ context.Context, q *db.Queries) error { return fn(q) })
}

// WithTx is InTx that also carries the transaction in the context passed to fn, so code called
// from fn (including other InTx calls) joins it.
func (s *Store) WithTx(ctx context.Context, fn func(ctx context.Context, q *db.Queries) error) error {
	var (
		tx  pgx.Tx
		err error
	)
	if outer, ok := ctx.Value(txKey{}).(pgx.Tx); ok {
		tx, err = outer.Begin(ctx) // a savepoint
	} else {
		tx, err = s.pool.BeginTx(ctx, pgx.TxOptions{})
	}
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := fn(context.WithValue(ctx, txKey{}, tx), db.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// IsNotFound reports whether err means a :one query matched no rows.
func IsNotFound(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// ConstraintName returns the violated constraint's name, or "" if err isn't a constraint violation.
func ConstraintName(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.ConstraintName
	}
	return ""
}
