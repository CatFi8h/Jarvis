// Package db owns the Postgres connection pool (pgx/v5). Postgres is the
// platform's single source of truth; this package only knows how to connect.
// Schema and queries live in internal/store.
//
// Open pings with retry for up to 30 s, because in docker compose (and after a
// host reboot) the bot can come up a moment before Postgres accepts
// connections; failing fast there would just mean a restart loop.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"

	"jarvis-bot/internal/platform/config"
	platformlog "jarvis-bot/internal/platform/log"
)

const (
	connectTimeout = 30 * time.Second // total budget for the initial ping
	retryEvery     = time.Second
)

// Open creates the pool and waits until Postgres answers a ping (up to 30 s).
// The caller closes the pool on shutdown.
func Open(ctx context.Context, c config.DB) (*pgxpool.Pool, error) {
	pc, err := pgxpool.ParseConfig(c.URL)
	if err != nil {
		// pgx's error can echo the URL; don't leak the password into logs.
		return nil, errors.New("DATABASE_URL: cannot parse connection string")
	}
	pc.MaxConns = c.MaxConns
	return OpenConfig(ctx, pc)
}

// OpenConfig is Open for an already parsed pool config (tests set
// search_path through it).
func OpenConfig(ctx context.Context, pc *pgxpool.Config) (*pgxpool.Pool, error) {
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, fmt.Errorf("db: create pool: %w", err)
	}
	if err := pingWithRetry(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

func pingWithRetry(ctx context.Context, pool *pgxpool.Pool) error {
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	log := platformlog.For("db")
	for attempt := 1; ; attempt++ {
		pingCtx, pingCancel := context.WithTimeout(ctx, 5*time.Second)
		err := pool.Ping(pingCtx)
		pingCancel()
		if err == nil {
			if attempt > 1 {
				log.Info("connected", "attempts", attempt)
			}
			return nil
		}
		if attempt == 1 {
			log.Warn("postgres not reachable yet, retrying", "err", err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("db: postgres not reachable after %s: %w", connectTimeout, err)
		case <-time.After(retryEvery):
		}
	}
}

// SQL wraps the pool as a database/sql handle (for goose). Closing it does
// not close the pool.
func SQL(pool *pgxpool.Pool) *sql.DB { return stdlib.OpenDBFromPool(pool) }
