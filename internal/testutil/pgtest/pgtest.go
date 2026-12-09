// Package pgtest gives tests an isolated, migrated Postgres database.
//
// One container is started per test binary. Migrations run once into a template database, and
// each call to New clones it (CREATE DATABASE ... TEMPLATE), so tests are isolated and can run
// in parallel. Tests are skipped under -short.
package pgtest

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/cn505240/ascend/migrations"
)

const templateDB = "ascend_template"

var (
	once    sync.Once
	baseURL *url.URL
	initErr error
	counter atomic.Int64
)

// New returns a pool connected to a fresh, fully migrated database.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping Postgres test in -short mode")
	}
	once.Do(func() { initErr = start() })
	if initErr != nil {
		t.Fatalf("starting Postgres: %v", initErr)
	}

	name := fmt.Sprintf("test_%d_%d", time.Now().UnixNano(), counter.Add(1))
	admin, err := sql.Open("pgx", baseURL.String())
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err := admin.ExecContext(t.Context(), fmt.Sprintf("CREATE DATABASE %s TEMPLATE %s", name, templateDB)); err != nil {
		t.Fatalf("creating test database: %v", err)
	}

	u := *baseURL
	u.Path = "/" + name
	pool, err := pgxpool.New(context.Background(), u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func start() error {
	ctx := context.Background()
	ctr, err := tcpostgres.Run(ctx, "postgres:17",
		tcpostgres.WithDatabase(templateDB),
		tcpostgres.WithUsername("app"),
		tcpostgres.WithPassword("app"),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).WithStartupTimeout(60*time.Second)),
	)
	if err != nil {
		return err
	}
	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		return err
	}
	tmplURL, err := url.Parse(dsn)
	if err != nil {
		return err
	}
	if err := migrate(tmplURL.String()); err != nil {
		return fmt.Errorf("migrating template database: %w", err)
	}

	// Connect through the maintenance database so the template has no open connections.
	u := *tmplURL
	u.Path = "/postgres"
	baseURL = &u
	return nil
}

func migrate(dsn string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	goose.SetBaseFS(migrations.FS)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	if err := goose.Up(db, "."); err != nil {
		return err
	}
	// Close goose's connection before the template is cloned.
	return db.Close()
}
