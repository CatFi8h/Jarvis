package store

import (
	"errors"

	"github.com/jackc/pgx/v5"

	"jarvis-bot/internal/store/storedb"
)

// ErrNotFound is returned when a row doesn't exist — or, for user-scoped
// lookups, belongs to someone else (callers can't tell the two apart, by
// design).
var ErrNotFound = errors.New("not found")

// DBTX is what repositories run on: a *pgxpool.Pool or a pgx.Tx (the JSON
// import runs everything in one transaction so --dry-run can roll back).
type DBTX = storedb.DBTX

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
