package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"jarvis-bot/internal/store"
	"jarvis-bot/internal/store/storetest"
)

func day(s string) *time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return &t
}

func TestUsersRepo(t *testing.T) {
	d := storetest.New(t)
	ctx := context.Background()
	users := store.NewUsers(d.Pool)

	u, err := users.UpsertFromTelegram(ctx, 100, "ann", "Ann", "ru-RU")
	if err != nil {
		t.Fatal(err)
	}
	if u.Lang != "ru" || *u.Username != "ann" {
		t.Fatalf("created: %+v", u)
	}
	// Later upsert refreshes profile but keeps the stored language.
	u2, err := users.UpsertFromTelegram(ctx, 100, "", "Annie", "de")
	if err != nil {
		t.Fatal(err)
	}
	if u2.ID != u.ID || u2.Lang != "ru" || u2.Username != nil || *u2.FirstName != "Annie" {
		t.Fatalf("refreshed: %+v", u2)
	}
	if got, _ := users.UpsertFromTelegram(ctx, 101, "", "", "de"); got.Lang != "en" {
		t.Fatalf("unsupported language should fall back to en, got %q", got.Lang)
	}

	e, err := users.Ensure(ctx, 100)
	if err != nil || e.ID != u.ID || *e.FirstName != "Annie" {
		t.Fatalf("Ensure must not touch profile: %+v %v", e, err)
	}
	if _, err := users.ByTelegramID(ctx, 999); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if err := users.SetLang(ctx, u.ID, "xx"); err == nil {
		t.Fatal("SetLang should reject unknown language")
	}
	if err := users.SetLang(ctx, u.ID, "ka"); err != nil {
		t.Fatal(err)
	}
	if err := users.TouchLastSeen(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := users.MarkBlockedBot(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := users.ByID(ctx, u.ID)
	if got.Lang != "ka" || got.LastSeenAt == nil || got.BlockedBotAt == nil {
		t.Fatalf("after updates: %+v", got)
	}

	// GR prefs and broadcast targets.
	b, _ := users.Ensure(ctx, 200)
	c, _ := users.Ensure(ctx, 300)
	for _, id := range []int64{u.ID, b.ID, c.ID} {
		if err := users.SetGRSubscribed(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	_ = users.SetGRMuted(ctx, b.ID, true)
	_ = users.SetGRHeartbeatOff(ctx, c.ID, true)
	alert, _ := users.GRTargets(ctx, true)
	beat, _ := users.GRTargets(ctx, false)
	if !equal(alert, []int64{100, 300}) || !equal(beat, []int64{100, 200}) {
		t.Fatalf("targets alert=%v heartbeat=%v", alert, beat)
	}
	// Subscribing again unmutes (as /gr_start did).
	_ = users.SetGRSubscribed(ctx, b.ID)
	if alert, _ = users.GRTargets(ctx, true); !equal(alert, []int64{100, 200, 300}) {
		t.Fatalf("resubscribe should unmute: %v", alert)
	}

	// Legacy import never overwrites an existing user.
	if _, ok, err := users.ImportLegacy(ctx, 100, false, true, true); ok || err != nil {
		t.Fatalf("import existing: ok=%v err=%v", ok, err)
	}
	if nu, ok, err := users.ImportLegacy(ctx, 400, true, true, false); !ok || err != nil || !nu.GrMuted {
		t.Fatalf("import new: %+v ok=%v err=%v", nu, ok, err)
	}
}

func TestWatchesUserScoping(t *testing.T) {
	d := storetest.New(t)
	ctx := context.Background()
	users := store.NewUsers(d.Pool)
	watches := store.NewWatches(d.Pool)

	a, _ := users.Ensure(ctx, 1)
	b, _ := users.Ensure(ctx, 2)
	params := json.RawMessage(`{"from":"56014","to":"57151","date":"2030-01-15","dep_time":"07:45"}`)
	wa, err := watches.Create(ctx, store.NewWatch{UserID: a.ID, Provider: "gr", Params: params,
		TargetKey: "56014-57151-2030-01-15", ExpiresOn: day("2030-01-15")})
	if err != nil {
		t.Fatal(err)
	}
	if wa.TelegramID != 1 || wa.Status != store.StatusActive || wa.ExpiresOn.Format("2006-01-02") != "2030-01-15" {
		t.Fatalf("created: %+v", wa)
	}

	// B can't see, cancel, or mute A's watch.
	if _, err := watches.Get(ctx, b.ID, wa.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("B Get A's watch: %v", err)
	}
	if ok, err := watches.Cancel(ctx, b.ID, wa.ID); ok || err != nil {
		t.Fatalf("B Cancel A's watch: ok=%v err=%v", ok, err)
	}
	if ok, _ := watches.SetMuted(ctx, b.ID, wa.ID, true); ok {
		t.Fatal("B muted A's watch")
	}
	if n, _ := watches.CancelAll(ctx, b.ID, "gr"); n != 0 {
		t.Fatalf("B CancelAll touched %d of A's watches", n)
	}
	if got, err := watches.Get(ctx, a.ID, wa.ID); err != nil || got.Status != store.StatusActive || got.Muted {
		t.Fatalf("A's watch changed: %+v %v", got, err)
	}
	if l, _ := watches.ListActiveByUser(ctx, b.ID, "gr"); len(l) != 0 {
		t.Fatalf("B lists %d watches", len(l))
	}

	// Result / alert / warned bookkeeping.
	if err := watches.UpdateResult(ctx, wa.ID, "AVAILABLE — 3 seats", "gr.result.available", map[string]any{"total": 3, "breakdown": "E: 3"}, true); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	_ = watches.SetLastAlert(ctx, wa.ID, now)
	_ = watches.SetWarned(ctx, wa.ID, true)
	got, _ := watches.Get(ctx, a.ID, wa.ID)
	if got.LastResultText() != "AVAILABLE — 3 seats" || got.LastResultKey == nil || *got.LastResultKey != "gr.result.available" || !jsonIs(got.LastResultArgs, `{"breakdown":"E: 3","total":3}`) || !got.Available || !got.LastAlertAt.Equal(now) || !got.WarnedNotFound {
		t.Fatalf("bookkeeping: %+v", got)
	}

	// Lookup by params, counts, list across users.
	if f, err := watches.FindActiveByParams(ctx, a.ID, "gr", params); err != nil || f.ID != wa.ID {
		t.Fatalf("FindActiveByParams: %+v %v", f, err)
	}
	wb, _ := watches.Create(ctx, store.NewWatch{UserID: b.ID, Provider: "gr", Params: params,
		TargetKey: "56014-57151-2030-01-15", ExpiresOn: day("2020-01-01")})
	if n, _ := watches.CountActiveByUser(ctx, a.ID, "gr"); n != 1 {
		t.Fatalf("count A = %d", n)
	}
	if all, _ := watches.ListActive(ctx, "gr"); len(all) != 2 || all[0].TelegramID != 1 || all[1].TelegramID != 2 {
		t.Fatalf("ListActive: %+v", all)
	}

	// Expiry returns the expired watch with its owner, and only that one.
	exp, err := watches.ExpireBefore(ctx, *day("2025-06-01"))
	if err != nil || len(exp) != 1 || exp[0].ID != wb.ID || exp[0].TelegramID != 2 || exp[0].Status != store.StatusExpired {
		t.Fatalf("ExpireBefore: %+v %v", exp, err)
	}

	// Owner cancels.
	if ok, err := watches.Cancel(ctx, a.ID, wa.ID); !ok || err != nil {
		t.Fatalf("A Cancel: ok=%v err=%v", ok, err)
	}
	if ok, _ := watches.Cancel(ctx, a.ID, wa.ID); ok {
		t.Fatal("second cancel should be a no-op")
	}
	if all, _ := watches.ListActive(ctx, "gr"); len(all) != 0 {
		t.Fatalf("still active: %+v", all)
	}
}

func TestSettingsCache(t *testing.T) {
	d := storetest.New(t)
	ctx := context.Background()
	s := store.NewSettings(d.Pool)

	v, err := store.GetSetting[float64](ctx, s, "gr.max_rps")
	if err != nil || v != 0.5 {
		t.Fatalf("seeded gr.max_rps = %v, %v", v, err)
	}
	if iv, _ := store.GetSetting[string](ctx, s, "gr.check_interval"); iv != "60s" {
		t.Fatalf("gr.check_interval = %q", iv)
	}
	if _, err := store.GetSetting[int](ctx, s, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing key: %v", err)
	}

	// Another writer changes the row: a cached reader keeps the old value
	// for up to 30 s, then sees the new one.
	other := store.NewSettings(d.Pool)
	if err := other.Set(ctx, "gr.max_rps", 2); err != nil {
		t.Fatal(err)
	}
	if v, _ = store.GetSetting[float64](ctx, s, "gr.max_rps"); v != 0.5 {
		t.Fatalf("within TTL should be cached 0.5, got %v", v)
	}
	if v, _ = store.GetSetting[float64](ctx, other, "gr.max_rps"); v != 2 {
		t.Fatalf("writer sees its own value immediately, got %v", v)
	}
	store.SetClock(s, func() time.Time { return time.Now().Add(31 * time.Second) })
	if v, _ = store.GetSetting[float64](ctx, s, "gr.max_rps"); v != 2 {
		t.Fatalf("after TTL want 2, got %v", v)
	}
}

func equal(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func jsonIs(raw []byte, want string) bool {
	var a, b any
	_ = json.Unmarshal(raw, &a)
	_ = json.Unmarshal([]byte(want), &b)
	return reflect.DeepEqual(a, b)
}
