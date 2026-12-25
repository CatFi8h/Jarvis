package notify

import (
	"context"
	"encoding/json"
	"testing"

	"jarvis-bot/internal/i18n"
	"jarvis-bot/internal/store"
	"jarvis-bot/internal/store/storetest"
	"jarvis-bot/internal/watch"
)

func TestOutboxOnPostgres(t *testing.T) {
	d := storetest.New(t)
	ctx := context.Background()
	users, watches, notes := store.NewUsers(d.Pool), store.NewWatches(d.Pool), store.NewNotifications(d.Pool)

	blocker, _ := users.UpsertFromTelegram(ctx, 111, "b", "B", "en")
	ok, _ := users.UpsertFromTelegram(ctx, 222, "o", "O", "ka")
	w, err := watches.Create(ctx, store.NewWatch{UserID: blocker.ID, Provider: "gr", Params: json.RawMessage(`{}`), TargetKey: "t"})
	if err != nil {
		t.Fatal(err)
	}
	p := watch.Payload{Msg: i18n.M("gr.expired", "id", 1, "route", "A→B", "date", "2030-01-01", "target", "N1")}
	for _, uid := range []int64{blocker.ID, blocker.ID, ok.ID} {
		if _, err := notes.Insert(ctx, uid, nil, "system", p); err != nil {
			t.Fatal(err)
		}
	}

	f, client := newFakeTelegram(t)
	f.reply = func(chatID string, _ int) (int, string) {
		if chatID == "111" {
			return 403, `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`
		}
		return 0, ""
	}
	sent, err := New(store.NewOutbox(d.Pool), client, nil).Flush(ctx)
	if err != nil || sent != 1 {
		t.Fatalf("sent=%d err=%v", sent, err)
	}

	u, _ := users.ByID(ctx, blocker.ID)
	if u.BlockedBotAt == nil {
		t.Fatal("blocked_bot_at not set")
	}
	if got, _ := watches.Get(ctx, blocker.ID, w.ID); got.Status != store.StatusPaused {
		t.Fatalf("watch status %s, want paused", got.Status)
	}
	if n, _ := notes.CountByStatus(ctx, "failed"); n != 2 {
		t.Fatalf("failed = %d, want both of the blocker's", n)
	}
	if n, _ := notes.CountByStatus(ctx, "sent"); n != 1 {
		t.Fatalf("sent = %d", n)
	}
	// The other user got it in Georgian.
	if c := f.sent(); len(c) != 1 || c[0].chatID != "222" || c[0].text == "" || c[0].text[:4] != "🗓" {
		t.Fatalf("delivered %+v", c)
	}

	// Coming back (any message) unblocks and resumes the paused watches.
	if err := users.Unblock(ctx, blocker.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := watches.Get(ctx, blocker.ID, w.ID); got.Status != store.StatusActive {
		t.Fatalf("after unblock status %s", got.Status)
	}
}
