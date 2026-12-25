package auth

import (
	"context"
	"errors"
	"fmt"

	"jarvis-bot/internal/store"
)

// DefaultMaxActiveWatches applies when quota.<plan>.max_active_watches is
// missing from app_settings.
const DefaultMaxActiveWatches = 5

// QuotaError is returned when a plan limit would be exceeded.
type QuotaError struct {
	Plan  string
	Limit int
}

// CodeQuotaExceeded is the API error code for QuotaError.
const CodeQuotaExceeded = "quota_exceeded"

func (e *QuotaError) Error() string {
	return fmt.Sprintf("%s: the %s plan allows %d active watches", CodeQuotaExceeded, e.Plan, e.Limit)
}

// AsQuota reports whether err is a QuotaError.
func AsQuota(err error) (*QuotaError, bool) {
	var q *QuotaError
	ok := errors.As(err, &q)
	return q, ok
}

// WatchCounter counts a user's active watches (all providers).
type WatchCounter interface {
	CountAllActive(ctx context.Context, userID int64) (int, error)
}

// Quotas enforces plan limits from app_settings (quota.<plan>.*).
// quota.<plan>.min_check_interval is reserved and not enforced yet.
type Quotas struct {
	watches  WatchCounter
	settings *store.Settings
}

// NewQuotas returns the quota checker.
func NewQuotas(w WatchCounter, s *store.Settings) *Quotas { return &Quotas{watches: w, settings: s} }

// MaxActiveWatches is the plan's limit.
func (q *Quotas) MaxActiveWatches(ctx context.Context, plan string) int {
	n, err := store.GetSetting[int](ctx, q.settings, "quota."+plan+".max_active_watches")
	if err != nil || n <= 0 {
		return DefaultMaxActiveWatches
	}
	return n
}

// CheckNewWatch returns a *QuotaError if the user may not create another
// active watch.
func (q *Quotas) CheckNewWatch(ctx context.Context, userID int64, plan string) error {
	limit := q.MaxActiveWatches(ctx, plan)
	n, err := q.watches.CountAllActive(ctx, userID)
	if err != nil {
		return fmt.Errorf("count watches: %w", err)
	}
	if n >= limit {
		return &QuotaError{Plan: plan, Limit: limit}
	}
	return nil
}
