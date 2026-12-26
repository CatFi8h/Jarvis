package store_test

import (
	"context"
	"testing"
	"time"

	"jarvis-bot/internal/store"
	"jarvis-bot/internal/store/storetest"
	"jarvis-bot/internal/watch"
)

// A setting changed through one instance (the API) reaches another (the
// leader's scheduler) within the cache TTL, without a restart.
func TestSettingChangeReachesOtherInstanceWithinTTL(t *testing.T) {
	d := storetest.New(t)
	ctx := context.Background()
	api, leader := store.NewSettings(d.Pool), store.NewSettings(d.Pool)
	now := time.Now()
	store.SetClock(leader, func() time.Time { return now })
	sched := watch.SettingsFrom{S: leader}

	if got := sched.Duration(ctx, "gr.check_interval", 0); got != time.Minute {
		t.Fatalf("seeded interval %v", got)
	}
	if err := api.Set(ctx, "gr.check_interval", "2m"); err != nil {
		t.Fatal(err)
	}
	if got := sched.Duration(ctx, "gr.check_interval", 0); got != time.Minute {
		t.Fatalf("cached value should still be served right after the change, got %v", got)
	}
	now = now.Add(31 * time.Second)
	if got := sched.Duration(ctx, "gr.check_interval", 0); got != 2*time.Minute {
		t.Fatalf("after the TTL the leader reads %v, want 2m", got)
	}
}

// Touching a user records an activity day; the dashboard compares DAU of the
// last complete day with the same weekday a week earlier.
func TestActivityDaysAndKPIs(t *testing.T) {
	d := storetest.New(t)
	ctx := context.Background()
	users := store.NewUsers(d.Pool)
	a, err := users.UpsertFromTelegram(ctx, 1, "a", "A", "en")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := users.UpsertFromTelegram(ctx, 2, "b", "B", "en")
	if err := users.TouchLastSeen(ctx, a.ID); err != nil { // same day: still one row
		t.Fatal(err)
	}
	var today int
	if err := d.Pool.QueryRow(ctx, `SELECT count(*) FROM user_activity_days WHERE day = $1`, store.BusinessDay(time.Now())).Scan(&today); err != nil || today != 2 {
		t.Fatalf("today's activity rows = %d (%v), want 2", today, err)
	}
	yesterday := store.BusinessDay(time.Now()).AddDate(0, 0, -1)
	if _, err := d.Pool.Exec(ctx, `INSERT INTO user_activity_days (day, user_id) VALUES ($1, $2), ($1, $3), ($4, $2)`,
		yesterday, a.ID, b.ID, yesterday.AddDate(0, 0, -7)); err != nil {
		t.Fatal(err)
	}
	st, err := store.NewReads(d.Pool).AdminStats(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if k := st.KPIs; k.Dau != 2 || k.DauPrev != 1 || k.UsersTotal != 2 || k.UsersTotalPrev != 0 || k.New7d != 2 {
		t.Fatalf("kpis %+v", k)
	}
}
