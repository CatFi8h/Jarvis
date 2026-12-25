// Package storetest gives DB tests an isolated, migrated database. Each call
// to New creates a fresh schema (test_<random>) in TEST_DATABASE_URL, points
// the pool's search_path at it, runs every migration, and drops the schema when
// the test ends — so tests can run in parallel against one Postgres without
// seeing each other's rows, and leave nothing behind.
//
// Tests are skipped when TEST_DATABASE_URL is unset (locally: `make db-up` and
// export the URL from .env.example); under CI=true they fail instead.
package storetest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jarvis-bot/internal/platform/config"
	"jarvis-bot/internal/platform/db"
	"jarvis-bot/internal/store"
)

// EnvVar names the connection string used by DB tests.
const EnvVar = "TEST_DATABASE_URL"

// DB is a migrated, test-private schema.
type DB struct {
	Pool   *pgxpool.Pool // search_path = Schema
	SQL    *sql.DB       // same pool via database/sql (for goose)
	Schema string
}

// New returns a fresh migrated schema, or skips the test without
// TEST_DATABASE_URL.
func New(t testing.TB) *DB {
	t.Helper()
	d := NewEmpty(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := store.MigrateUp(ctx, d.SQL); err != nil {
		t.Fatalf("storetest: migrate up: %v", err)
	}
	return d
}

// NewEmpty is New without running migrations.
func NewEmpty(t testing.TB) *DB {
	t.Helper()
	url := config.TestDatabaseURL()
	if url == "" {
		if config.InCI() {
			t.Fatalf("%s must be set in CI", EnvVar)
		}
		t.Skipf("%s not set; skipping DB test", EnvVar)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	schema := "test_" + randHex(6)
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("storetest: connect: %v", err)
	}
	defer admin.Close(ctx)
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("storetest: create schema: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		c, err := pgx.Connect(ctx, url)
		if err != nil {
			t.Errorf("storetest: cleanup connect: %v", err)
			return
		}
		defer c.Close(ctx)
		if _, err := c.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("storetest: drop schema %s: %v", schema, err)
		}
	})

	pc, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("storetest: parse %s: %v", EnvVar, err)
	}
	pc.MaxConns = 4
	pc.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := db.OpenConfig(ctx, pc)
	if err != nil {
		t.Fatalf("storetest: open pool: %v", err)
	}
	sqlDB := db.SQL(pool)
	// Registered after the DROP cleanup, so it runs first (LIFO): connections
	// are released before the schema is dropped.
	t.Cleanup(func() {
		_ = sqlDB.Close()
		pool.Close()
	})
	return &DB{Pool: pool, SQL: sqlDB, Schema: schema}
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
