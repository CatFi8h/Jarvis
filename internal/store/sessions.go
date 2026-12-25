package store

import (
	"context"
	"fmt"
	"time"

	"jarvis-bot/internal/store/storedb"
)

// Sessions is the sessions repository. Callers pass the SHA-256 of the
// session token; the token itself never reaches the database.
type Sessions struct{ q *storedb.Queries }

// NewSessions returns a Sessions repository over db.
func NewSessions(db DBTX) *Sessions { return &Sessions{q: storedb.New(db)} }

// Create stores a session.
func (s *Sessions) Create(ctx context.Context, tokenHash []byte, userID int64, expires time.Time, userAgent string) error {
	if err := s.q.CreateSession(ctx, storedb.CreateSessionParams{
		TokenHash: tokenHash, UserID: userID, ExpiresAt: expires, UserAgent: nilIfEmpty(userAgent),
	}); err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// Lookup returns the session's user and expiry, or ErrNotFound.
func (s *Sessions) Lookup(ctx context.Context, tokenHash []byte) (User, time.Time, error) {
	row, err := s.q.GetSessionUser(ctx, tokenHash)
	if err != nil {
		return User{}, time.Time{}, notFound(err)
	}
	return row.User, row.SessionExpiresAt, nil
}

// Extend moves the expiry (sliding sessions).
func (s *Sessions) Extend(ctx context.Context, tokenHash []byte, expires time.Time) error {
	return s.q.ExtendSession(ctx, storedb.ExtendSessionParams{TokenHash: tokenHash, ExpiresAt: expires})
}

// Delete removes a session (logout).
func (s *Sessions) Delete(ctx context.Context, tokenHash []byte) error {
	return s.q.DeleteSession(ctx, tokenHash)
}

// DeleteExpired removes expired sessions and returns how many.
func (s *Sessions) DeleteExpired(ctx context.Context) (int, error) {
	n, err := s.q.DeleteExpiredSessions(ctx)
	return int(n), err
}
