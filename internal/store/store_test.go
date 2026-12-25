package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"jarvis-bot/internal/store"
	"jarvis-bot/internal/store/storedb"
	"jarvis-bot/internal/store/storetest"
)

func ptr[T any](v T) *T { return &v }

func TestMigrateUserSettingsDown(t *testing.T) {
	d := storetest.New(t) // migrate up
	ctx := context.Background()
	q := storedb.New(d.Pool)

	// Status: 0001 applied.
	st, err := store.Status(ctx, d.SQL)
	if err != nil {
		t.Fatal(err)
	}
	if len(st) == 0 || st[0].Version != 1 || !st[0].Applied {
		t.Fatalf("status = %+v, want 0001 applied", st)
	}

	// Insert / select a user; upsert is idempotent on telegram_id.
	u, err := q.UpsertUser(ctx, storedb.UpsertUserParams{TelegramID: 42, Username: ptr("igor"), Lang: "ru"})
	if err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}
	if u.Role != "user" || u.Plan != "free" || u.Lang != "ru" || u.LastSeenAt != nil {
		t.Fatalf("defaults: %+v", u)
	}
	u2, err := q.UpsertUser(ctx, storedb.UpsertUserParams{TelegramID: 42, Username: ptr("igor2"), Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if u2.ID != u.ID || *u2.Username != "igor2" || u2.Lang != "ru" || u2.LastSeenAt == nil {
		t.Fatalf("upsert should update profile, keep id and lang: %+v", u2)
	}
	got, err := q.GetUserByTelegramID(ctx, 42)
	if err != nil || got.ID != u.ID {
		t.Fatalf("GetUserByTelegramID: %+v, %v", got, err)
	}
	if _, err := q.GetUserByID(ctx, u.ID+1000); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("missing user: want ErrNoRows, got %v", err)
	}

	// CHECK constraints reject unknown enum values.
	if _, err := q.UpsertUser(ctx, storedb.UpsertUserParams{TelegramID: 7, Lang: "de"}); err == nil {
		t.Fatal("lang 'de' should violate CHECK")
	}

	// Settings defaults are seeded.
	want := map[string]string{
		"gr.check_interval":             `"60s"`,
		"gr.max_rps":                    `0.5`,
		"alert_repeat":                  `"10m"`,
		"heartbeat_every":               `"6h"`,
		"quota.free.max_active_watches": `5`,
		"retention.poll_runs_days":      `30`,
		"retention.seat_snapshots_days": `180`,
		"retention.notifications_days":  `90`,
		"nike.check_interval":           `"10m"`, // 0003
		"nike.max_rps":                  `0.2`,
		"quota.free.min_check_interval": `"60s"`, // 0005
	}
	list, err := q.ListSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != len(want) {
		t.Fatalf("got %d settings, want %d", len(list), len(want))
	}
	for _, s := range list {
		if w, ok := want[s.Key]; !ok || !jsonEqual(t, s.Value, w) {
			t.Errorf("setting %s = %s, want %s", s.Key, s.Value, w)
		}
	}
	if s, err := q.SetSetting(ctx, storedb.SetSettingParams{Key: "gr.max_rps", Value: json.RawMessage(`1`)}); err != nil || string(s.Value) != "1" {
		t.Fatalf("SetSetting: %+v, %v", s, err)
	}

	// Down to zero drops everything; up again works.
	if err := store.MigrateDownTo(ctx, d.SQL, 0); err != nil {
		t.Fatalf("down to 0: %v", err)
	}
	var n int
	if err := d.Pool.QueryRow(ctx,
		`SELECT count(*) FROM information_schema.tables WHERE table_schema = $1 AND table_name <> 'goose_db_version'`,
		d.Schema).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d tables left after down to 0", n)
	}
	if ran, err := store.MigrateUp(ctx, d.SQL); err != nil || ran != len(st) {
		t.Fatalf("re-up: ran=%d err=%v", ran, err)
	}
}

func jsonEqual(t *testing.T, got json.RawMessage, want string) bool {
	t.Helper()
	var a, b any
	if err := json.Unmarshal(got, &a); err != nil {
		t.Fatalf("bad JSON %s: %v", got, err)
	}
	_ = json.Unmarshal([]byte(want), &b)
	return a == b
}
