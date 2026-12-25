package store

import (
	"context"
	"fmt"
	"time"

	"jarvis-bot/internal/store/storedb"
)

// PollRun is one poll attempt (poll_runs row).
type PollRun struct {
	Provider, TargetKey string
	StartedAt           time.Time
	Duration            time.Duration
	HTTPStatus          int // 0 = unknown
	OK                  bool
	Error               string
}

// Snapshot is one seat_snapshots row.
type Snapshot struct {
	TrainNo, DepTime, SeatClass string
	FreeSeats                   int
	Price                       *float64
}

// Polls records poll runs and seat snapshots.
type Polls struct{ q *storedb.Queries }

// NewPolls returns a Polls repository over db.
func NewPolls(db DBTX) *Polls { return &Polls{q: storedb.New(db)} }

// Record inserts a poll_runs row.
func (p *Polls) Record(ctx context.Context, r PollRun) error {
	var status *int32
	if r.HTTPStatus != 0 {
		s := int32(r.HTTPStatus)
		status = &s
	}
	return p.q.InsertPollRun(ctx, storedb.InsertPollRunParams{
		Provider: r.Provider, TargetKey: r.TargetKey, StartedAt: r.StartedAt,
		DurationMs: int32(r.Duration.Milliseconds()), HttpStatus: status, Ok: r.OK, Error: nilIfEmpty(r.Error),
	})
}

// Count returns how many polls a target has had.
func (p *Polls) Count(ctx context.Context, provider, target string) (int, error) {
	n, err := p.q.CountPollRuns(ctx, storedb.CountPollRunsParams{Provider: provider, TargetKey: target})
	return int(n), err
}

// Latest returns the most recent free-seat count per (train, class).
func (p *Polls) Latest(ctx context.Context, provider, target string) (map[[2]string]int, error) {
	rows, err := p.q.LatestSeatSnapshots(ctx, storedb.LatestSeatSnapshotsParams{Provider: provider, TargetKey: target})
	if err != nil {
		return nil, fmt.Errorf("latest snapshots: %w", err)
	}
	out := make(map[[2]string]int, len(rows))
	for _, r := range rows {
		out[[2]string{r.TrainNo, r.SeatClass}] = int(r.FreeSeats)
	}
	return out, nil
}

// InsertSnapshots writes snapshot rows for one observation.
func (p *Polls) InsertSnapshots(ctx context.Context, provider, target string, at time.Time, snaps []Snapshot) error {
	for _, s := range snaps {
		if err := p.q.InsertSeatSnapshot(ctx, storedb.InsertSeatSnapshotParams{
			Provider: provider, TargetKey: target, TrainNo: s.TrainNo, DepTime: s.DepTime,
			SeatClass: s.SeatClass, FreeSeats: int32(s.FreeSeats), Price: s.Price, ObservedAt: at,
		}); err != nil {
			return fmt.Errorf("insert snapshot: %w", err)
		}
	}
	return nil
}
