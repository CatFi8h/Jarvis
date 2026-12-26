package store

import (
	"context"
	"fmt"
	"time"

	"jarvis-bot/internal/store/storedb"
)

// Retention deletes rows older than the retention.* settings (days): poll
// runs, seat snapshots and sent/failed notifications. Users, watches and the
// audit log are kept.
type Retention struct {
	q   *storedb.Queries
	set *Settings
}

// NewRetention returns a Retention over db reading days from set.
func NewRetention(db DBTX, set *Settings) *Retention { return &Retention{q: storedb.New(db), set: set} }

const retentionBatch = 5000

// RetentionResult counts deleted rows per table.
type RetentionResult struct{ PollRuns, Snapshots, Notifications int64 }

// Run deletes expired rows in batches and returns how many went.
func (r *Retention) Run(ctx context.Context, now time.Time) (RetentionResult, error) {
	var res RetentionResult
	jobs := []struct {
		key, name string
		def       int
		n         *int64
		del       func(time.Time) (int64, error)
	}{
		{"retention.poll_runs_days", "poll runs", 30, &res.PollRuns, func(b time.Time) (int64, error) {
			return r.q.DeleteOldPollRuns(ctx, storedb.DeleteOldPollRunsParams{Before: b, Batch: retentionBatch})
		}},
		{"retention.seat_snapshots_days", "seat snapshots", 180, &res.Snapshots, func(b time.Time) (int64, error) {
			return r.q.DeleteOldSnapshots(ctx, storedb.DeleteOldSnapshotsParams{Before: b, Batch: retentionBatch})
		}},
		{"retention.notifications_days", "notifications", 90, &res.Notifications, func(b time.Time) (int64, error) {
			return r.q.DeleteOldNotifications(ctx, storedb.DeleteOldNotificationsParams{Before: b, Batch: retentionBatch})
		}},
	}
	for _, j := range jobs {
		days, err := GetSetting[int](ctx, r.set, j.key)
		if err != nil || days < 1 {
			days = j.def
		}
		before := now.AddDate(0, 0, -days)
		for {
			n, err := j.del(before)
			if err != nil {
				return res, fmt.Errorf("retention %s: %w", j.name, err)
			}
			*j.n += n
			if n < retentionBatch || ctx.Err() != nil {
				break
			}
		}
	}
	return res, nil
}
