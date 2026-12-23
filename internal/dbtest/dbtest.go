// Package dbtest gives each test its own migrated schema in the local Docker database.
// Only test files import it.
package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	migrations "ezmonin/internal/db"
)

// DefaultDSN is the local Docker database from docker-compose.yml.
// EZMONIN_TEST_DATABASE_URL overrides it.
const DefaultDSN = "postgres://ezmonin:ezmonin@127.0.0.1:5441/ezmonin?sslmode=disable"

// New creates schema test_<random>, applies every migration in it, and drops it when the test ends.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("EZMONIN_TEST_DATABASE_URL")
	if dsn == "" {
		dsn = DefaultDSN
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(admin.Close)
	suffix := make([]byte, 6)
	rand.Read(suffix)
	schema := "test_" + hex.EncodeToString(suffix)
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema (is Docker Postgres running?): %v", err)
	}
	t.Cleanup(func() { admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := migrations.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return pool
}

// App opens a pool on owner's schema that signs in as the API role, like the API does.
func App(t *testing.T, owner *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	cfg, err := migrations.AppConfig(ctx, owner, owner.Config())
	if err != nil {
		t.Fatalf("app role: %v", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
