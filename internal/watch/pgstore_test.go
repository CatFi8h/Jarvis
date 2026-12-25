package watch_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jarvis-bot/internal/gr"
	"jarvis-bot/internal/notify"
	"jarvis-bot/internal/platform/config"
	grprov "jarvis-bot/internal/providers/gr"
	"jarvis-bot/internal/store"
	"jarvis-bot/internal/store/storetest"
	"jarvis-bot/internal/tg"
	"jarvis-bot/internal/watch"
)

// fixture serves the real ticket-search response with n free seats on N804.
type fixture struct {
	mu       sync.Mutex
	seats    int
	requests atomic.Int32
}

func (f *fixture) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	f.requests.Add(1)
	raw, _ := os.ReadFile("../providers/gr/testdata/response.json")
	var doc [][]map[string]any
	_ = json.Unmarshal(raw, &doc)
	f.mu.Lock()
	n := f.seats
	f.mu.Unlock()
	for _, r := range doc[0] {
		if r["rideNumber"] == float64(804) && n > 0 {
			r["availableSeatsClasses"] = []any{map[string]any{
				"availableNumberOfSeats": n,
				"seatClass":              map[string]any{"code": "E", "name": "Economy"},
				"priceOfSeats":           map[string]any{"amount": 35, "currencyCode": "GEL"},
			}}
		}
	}
	b, _ := json.Marshal(doc)
	_, _ = w.Write(b)
}

func (f *fixture) set(n int) { f.mu.Lock(); f.seats = n; f.mu.Unlock() }

type sentMsgs struct {
	mu  sync.Mutex
	got map[string][]string
}

func (s *sentMsgs) SendMessage(_ context.Context, chatID, text string, _ tg.SendOpts) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got[chatID] = append(s.got[chatID], text)
	return 1, nil
}

func TestSchedulerOnPostgres(t *testing.T) {
	d := storetest.New(t)
	ctx := context.Background()
	fx := &fixture{}
	srv := httptest.NewServer(fx)
	defer srv.Close()

	users, watches := store.NewUsers(d.Pool), store.NewWatches(d.Pool)
	prov := grprov.New(config.GR{APIEndpoint: srv.URL, CurlFile: t.TempDir() + "/none", Passengers: "1", Child: "0", Disabled: "0"})
	now := time.Now()
	clock := func() time.Time { return now }
	settings := store.NewSettings(d.Pool)
	_ = settings.Set(ctx, "gr.max_rps", 100)
	sched := watch.NewScheduler(watch.NewRegistry(prov),
		watch.NewPGStore(watches, store.NewPolls(d.Pool), store.NewNotifications(d.Pool)),
		watch.SettingsFrom{S: settings}, clock)
	app := gr.New(prov, gr.NewDBStore(users, watches, nil), sched)

	// Three users watch N804 on the same route+date; one of them is muted.
	date := time.Now().AddDate(0, 0, 2).Format("2006-01-02")
	for _, chat := range []string{"10", "20", "30"} {
		if got := app.Handle("en", chat, "search", "tb "+date+" 804"); !strings.Contains(got, "started") {
			t.Fatalf("search for %s: %q", chat, got)
		}
	}
	_ = app.Handle("en", "30", "stop", "")
	before := fx.requests.Load() // the three immediate checks

	tick := func(d time.Duration) { now = now.Add(d); sched.Tick(ctx) }
	tick(2 * time.Minute) // sold out
	if n := fx.requests.Load() - before; n != 1 {
		t.Fatalf("one tick made %d requests for 3 watches on one target", n)
	}
	polls := store.NewPolls(d.Pool)
	target := grprov.TargetKey(grprov.TbilisiCode, grprov.BatumiCode, date)
	if n, _ := polls.Count(ctx, "gr", target); n != 4 { // 3 checks + 1 tick
		t.Fatalf("poll_runs = %d, want 4", n)
	}

	var snaps int
	countSnaps := func() int {
		_ = d.Pool.QueryRow(ctx, "SELECT count(*) FROM seat_snapshots WHERE target_key = $1", target).Scan(&snaps)
		return snaps
	}
	base := countSnaps() // N202's one class from the captured response
	tick(2 * time.Minute)
	if countSnaps() != base {
		t.Fatalf("unchanged poll added snapshots: %d → %d", base, snaps)
	}
	fx.set(3)
	tick(2 * time.Minute) // seats appear → 1 snapshot row + alerts for 10 and 20
	if countSnaps() != base+1 {
		t.Fatalf("seat change should add exactly 1 row, got %d → %d", base, snaps)
	}
	tick(2 * time.Minute)
	if countSnaps() != base+1 {
		t.Fatal("unchanged seats added a row")
	}
	fx.set(0)
	tick(2 * time.Minute) // sold out again → a 0 row
	if countSnaps() != base+2 {
		t.Fatalf("vanished class should add a 0 row, got %d", snaps-base)
	}

	// The temporary sender delivers the queued alerts to the owners only.
	sent := &sentMsgs{got: map[string][]string{}}
	sender := notify.New(store.NewOutbox(d.Pool), sent, nil)
	if n, _ := sender.Flush(ctx); n != 2 {
		t.Fatalf("sent %d notifications, want 2: %v", n, sent.got)
	}
	for _, chat := range []string{"10", "20"} {
		if len(sent.got[chat]) != 1 || !strings.Contains(sent.got[chat][0], "seats available") {
			t.Fatalf("chat %s got %q", chat, sent.got[chat])
		}
	}
	if len(sent.got["30"]) != 0 {
		t.Fatalf("muted chat got %q", sent.got["30"])
	}
	if n, _ := sender.Flush(ctx); n != 0 {
		t.Fatalf("re-sent %d notifications", n)
	}

	// /gr_list shows the persisted result.
	if l := app.Handle("en", "10", "list", ""); !strings.Contains(l, "no seats (sold out)") {
		t.Fatalf("list: %q", l)
	}
}
