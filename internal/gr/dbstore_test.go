package gr

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"jarvis-bot/internal/store"
	"jarvis-bot/internal/store/storetest"
	"jarvis-bot/internal/tg"
)

// TestDBStoreAlertsAndRestart runs the watcher on the real Postgres store:
// alerts reach only the owning, unmuted chat, and a fresh watcher (= bot
// restart) sees the same searches, results and preferences.
func TestDBStoreAlertsAndRestart(t *testing.T) {
	d := storetest.New(t)
	ctx := context.Background()
	newStore := func() Store { return NewDBStore(store.NewUsers(d.Pool), store.NewWatches(d.Pool)) }

	w := newMergeWatcher(t)
	w.store = newStore()
	withSeats(t, w)
	sent := &sentMessages{byID: map[string][]string{}}
	w.tg = &tg.Telegram{Token: "test", HTTP: &http.Client{Transport: sent}}
	w.cfg.AlertRepeat = time.Hour

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	if got := w.Handle("10", "search", "tb "+date+" 804"); !strings.Contains(got, "started") {
		t.Fatalf("search: %q", got)
	}
	_ = w.Handle("30", "search", "tb "+date+" 804")
	_ = w.Handle("30", "stop", "")
	_ = w.Handle("40", "start", "") // subscribed, no searches
	_ = w.Handle("10", "heartbeat_off", "")

	w.checkAll(true)
	if len(sent.byID["10"]) != 1 || !strings.Contains(sent.byID["10"][0], "N804") {
		t.Fatalf("owner alert: %v", sent.byID)
	}
	if len(sent.byID["30"])+len(sent.byID["40"]) != 0 {
		t.Fatalf("muted/other chats alerted: %v", sent.byID)
	}

	// "Restart": a new watcher over a new store instance, same database.
	w2 := newMergeWatcher(t)
	w2.store = newStore()
	list := w2.Handle("10", "list", "")
	if !strings.Contains(list, "N804") || !strings.Contains(list, "AVAILABLE — 3 seats") {
		t.Fatalf("after restart /gr_list = %q", list)
	}
	status := w2.StatusLine("10")
	if !strings.Contains(status, "alerts: on | heartbeat: off") {
		t.Fatalf("after restart prefs = %q", status)
	}
	if s := w2.StatusLine("30"); !strings.Contains(s, "alerts: off") {
		t.Fatalf("chat 30 should stay muted: %q", s)
	}
	beat, _ := w2.store.Targets(ctx, false)
	if strings.Join(beat, ",") != "30,40" {
		t.Fatalf("heartbeat targets after restart = %v", beat)
	}
	// Alert throttle survives the restart (last_alert_at persisted).
	withSeats(t, w2)
	w2.tg = w.tg
	w2.cfg.AlertRepeat = time.Hour
	w2.checkAll(true)
	if len(sent.byID["10"]) != 1 {
		t.Fatalf("re-alerted after restart within AlertRepeat: %v", sent.byID["10"])
	}

	// Other chats can't touch chat 10's search.
	all, _ := w2.store.ActiveSearches(ctx)
	if got := w2.Handle("30", "cancel", "all"); !strings.Contains(got, "Cancelled 1") {
		t.Fatalf("chat 30 cancel all: %q", got)
	}
	for _, s := range all {
		if s.ChatID == "10" {
			if got := w2.Handle("30", "cancel", itoa(s.ID)); !strings.Contains(got, "not found") {
				t.Fatalf("chat 30 cancelled chat 10's search: %q", got)
			}
		}
	}
	if l, _ := w2.store.ChatSearches(ctx, "10"); len(l) != 1 {
		t.Fatalf("chat 10 searches = %d", len(l))
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
