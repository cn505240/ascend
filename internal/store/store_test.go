package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cn505240/ascend/internal/store"
	"github.com/cn505240/ascend/internal/store/db"
	"github.com/cn505240/ascend/internal/testutil/pgtest"
)

func insertUser(ctx context.Context, q *db.Queries, email string) error {
	return q.InsertUser(ctx, db.InsertUserParams{ID: uuid.New(), Email: email, DisplayName: email, Role: "member", Active: true})
}

func countUsers(t *testing.T, ctx context.Context, st *store.Store) int {
	t.Helper()
	users, err := st.Q(ctx).ListAllUsers(ctx)
	require.NoError(t, err)
	return len(users)
}

func TestNestedTransactionsJoinTheOuterOne(t *testing.T) {
	t.Parallel()
	st := store.New(pgtest.New(t))
	ctx := t.Context()

	err := st.WithTx(ctx, func(ctx context.Context, _ *db.Queries) error {
		require.NoError(t, st.InTx(ctx, func(q *db.Queries) error { return insertUser(ctx, q, "a@x") }))
		assert.Equal(t, 1, countUsers(t, ctx, st), "Q(ctx) sees the transaction's uncommitted writes")

		// A failing inner transaction rolls back to its savepoint only.
		inner := st.InTx(ctx, func(q *db.Queries) error {
			require.NoError(t, insertUser(ctx, q, "b@x"))
			return errors.New("boom")
		})
		require.Error(t, inner)
		assert.Equal(t, 1, countUsers(t, ctx, st))
		return errors.New("roll everything back")
	})
	require.Error(t, err)
	assert.Equal(t, 0, countUsers(t, ctx, st), "the outer rollback undoes the committed inner transaction")
}

func TestTransactionsSurviveAFailedStatementViaSavepoints(t *testing.T) {
	t.Parallel()
	st := store.New(pgtest.New(t))
	ctx := t.Context()

	err := st.WithTx(ctx, func(ctx context.Context, q *db.Queries) error {
		require.NoError(t, insertUser(ctx, q, "a@x"))
		dup := st.InTx(ctx, func(q *db.Queries) error { return insertUser(ctx, q, "a@x") })
		assert.Equal(t, "users_email_key", store.ConstraintName(dup))
		// The outer transaction is still usable after the inner one failed.
		return insertUser(ctx, q, "b@x")
	})
	require.NoError(t, err)
	assert.Equal(t, 2, countUsers(t, ctx, st))
}
