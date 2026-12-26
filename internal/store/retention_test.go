package store_test

import (
	"context"
	"testing"
	"time"

	"jarvis-bot/internal/store"
	"jarvis-bot/internal/store/storetest"
)

func TestRetentionDeletesOnlyExpiredRows(t *testing.T) {
	d := storetest.New(t)
	ctx := context.Background()
	set := store.NewSettings(d.Pool)
	if err := set.Set(ctx, "retention.poll_runs_days", 7); err != nil {
		t.Fatal(err)
	}
	u, err := store.NewUsers(d.Pool).UpsertFromTelegram(ctx, 1, "a", "A", "en")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := d.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// poll runs: 8 days old (gone), 6 days old (kept)
	exec(`INSERT INTO poll_runs (provider, target_key, started_at, ok) VALUES ('gr','A',$1,true), ('gr','A',$2,true)`,
		now.AddDate(0, 0, -8), now.AddDate(0, 0, -6))
	// snapshots: default 180 days
	exec(`INSERT INTO seat_snapshots (provider, target_key, train_no, dep_time, seat_class, free_seats, observed_at)
	      VALUES ('gr','A','1','08:00','E',1,$1), ('gr','A','1','08:00','E',2,$2)`, now.AddDate(0, 0, -200), now.AddDate(0, 0, -10))
	// notifications: default 90 days; an old pending row is kept for the sender
	exec(`INSERT INTO notifications (user_id, kind, status, created_at) VALUES ($1,'system','sent',$2), ($1,'system','pending',$2), ($1,'system','sent',$3)`,
		u.ID, now.AddDate(0, 0, -100), now.AddDate(0, 0, -1))

	res, err := store.NewRetention(d.Pool, set).Run(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.PollRuns != 1 || res.Snapshots != 1 || res.Notifications != 1 {
		t.Fatalf("deleted %+v, want 1 of each", res)
	}
	for table, want := range map[string]int{"poll_runs": 1, "seat_snapshots": 1, "notifications": 2} {
		var n int
		if err := d.Pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil || n != want {
			t.Fatalf("%s has %d rows (%v), want %d", table, n, err, want)
		}
	}
}

func TestPendingMigrations(t *testing.T) {
	d := storetest.New(t) // migrated
	if p, err := store.Pending(context.Background(), d.SQL); err != nil || p {
		t.Fatalf("pending = %v, %v on a migrated schema", p, err)
	}
}
