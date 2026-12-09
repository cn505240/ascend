// Command seed loads the demo organization: users, groups and workflow templates. It refuses to
// run against a database that already has users.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cn505240/ascend/internal/app"
	"github.com/cn505240/ascend/internal/seed"
	"github.com/cn505240/ascend/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("seed failed", "err", err)
		os.Exit(1)
	}
}

func run() error {
	ctx := context.Background()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	st := store.New(pool)

	users, err := st.Q(ctx).ListAllUsers(ctx)
	if err != nil {
		return err
	}
	if len(users) > 0 {
		fmt.Println("already seeded; run `make db-down db-up migrate seed` for a fresh database")
		return nil
	}
	if err := seed.Directory(ctx, st.Q(ctx)); err != nil {
		return err
	}
	if err := seed.Templates(ctx, app.New(st)); err != nil {
		return err
	}
	fmt.Println("seeded the demo organization:")
	for _, line := range seed.Summary() {
		fmt.Println("  " + line)
	}
	return nil
}
