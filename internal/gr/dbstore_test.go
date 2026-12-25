package gr

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"jarvis-bot/internal/auth"
	"jarvis-bot/internal/store"
	"jarvis-bot/internal/store/storetest"
)

// TestDBStoreRestartAndScoping runs the commands on the Postgres store: a new
// app over a new store (= restart) sees the same searches and preferences, and
// chats can't touch each other's searches.
func TestDBStoreRestartAndScoping(t *testing.T) {
	d := storetest.New(t)
	newStore := func() Store { return NewDBStore(store.NewUsers(d.Pool), store.NewWatches(d.Pool), nil) }
	a, _ := newTestApp(t, nil)
	a.store = newStore()

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	if got := a.Handle("en", "10", "search", "tb "+date+" 804"); !strings.Contains(got, "started") {
		t.Fatalf("search: %q", got)
	}
	_ = a.Handle("en", "30", "search", "tb "+date+" 804")
	_ = a.Handle("en", "30", "stop", "")
	_ = a.Handle("en", "10", "heartbeat_off", "")

	b, _ := newTestApp(t, nil)
	b.store = newStore()
	if l := b.Handle("en", "10", "list", ""); !strings.Contains(l, "N804") {
		t.Fatalf("after restart /gr_list = %q", l)
	}
	if s := b.StatusLine("en", "10"); !strings.Contains(s, "alerts: on | heartbeat: off") {
		t.Fatalf("chat 10 prefs after restart: %q", s)
	}
	if s := b.StatusLine("en", "30"); !strings.Contains(s, "alerts: off") {
		t.Fatalf("chat 30 should stay muted: %q", s)
	}

	l10, _ := b.store.ChatSearches(context.Background(), "10")
	if got := b.Handle("en", "30", "cancel", itoa(l10[0].ID)); !strings.Contains(got, "not found") {
		t.Fatalf("chat 30 cancelled chat 10's search: %q", got)
	}
	if got := b.Handle("en", "30", "cancel", "all"); !strings.Contains(got, "Cancelled 1") {
		t.Fatalf("chat 30 cancel all: %q", got)
	}
	if l, _ := b.store.ChatSearches(context.Background(), "10"); len(l) != 1 {
		t.Fatalf("chat 10 searches = %d", len(l))
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestQuotaInCommandsAndAPI(t *testing.T) {
	d := storetest.New(t)
	ctx := context.Background()
	users, watches, settings := store.NewUsers(d.Pool), store.NewWatches(d.Pool), store.NewSettings(d.Pool)
	_ = settings.Set(ctx, "quota.free.max_active_watches", 1)
	a, _ := newTestApp(t, nil)
	a.store = NewDBStore(users, watches, auth.NewQuotas(watches, settings))

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	if got := a.Handle("en", "50", "search", "tb "+date+" 804"); !strings.Contains(got, "started") {
		t.Fatalf("first: %q", got)
	}
	if got := a.Handle("ru", "50", "search", "tb "+date+" 17:10"); !strings.Contains(got, "позволяет 1 активных") {
		t.Fatalf("over quota (bot): %q", got)
	}
	if _, err := a.CreateSearch("50", "tb", date, "", "17:10"); err == nil || !strings.Contains(err.Error(), "allows 1 active watches") {
		t.Fatalf("over quota (API): %v", err)
	}
}
