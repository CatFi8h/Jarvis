package gr

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"jarvis-bot/internal/tg"
)

// testdata/response.json is a real gr.com.ge ticket-search response for
// Tbilisi→Batumi: N202 (international, Yerevan→Batumi, departs Tbilisi 00:45)
// and N804 (departs Tbilisi 17:10).
func loadFixture(t *testing.T) []ride {
	t.Helper()
	body, err := os.ReadFile("testdata/response.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	rides, err := parseRides(body)
	if err != nil {
		t.Fatalf("parseRides: %v", err)
	}
	return rides
}

func TestSegmentTimesPreferred(t *testing.T) {
	rides := loadFixture(t)
	if len(rides) != 2 {
		t.Fatalf("want 2 rides, got %d", len(rides))
	}
	// N202's ride origin is Yerevan (dep 14:00) but the searched segment departs
	// Tbilisi at 00:45 — hhmm must report the segment time.
	if got := rides[0].hhmm(); got != "00:45" {
		t.Errorf("N202 hhmm = %q, want 00:45 (Tbilisi departure, not Yerevan)", got)
	}
	if got := rides[1].hhmm(); got != "17:10" {
		t.Errorf("N804 hhmm = %q, want 17:10", got)
	}
	if got := rides[0].arrHHMM(); got != "07:07" {
		t.Errorf("N202 arrHHMM = %q, want 07:07", got)
	}
}

func TestFindRide(t *testing.T) {
	rides := loadFixture(t)
	cases := []struct {
		name    string
		search  Search
		wantNum int
		wantOK  bool
	}{
		{"by number", Search{TrainNum: "804"}, 804, true},
		{"by segment time", Search{DepTime: "17:10"}, 804, true},
		{"by loose time", Search{DepTime: "0:45"}, 202, true},
		{"number+time match", Search{TrainNum: "202", DepTime: "00:45"}, 202, true},
		{"number+wrong time", Search{TrainNum: "202", DepTime: "14:00"}, 0, false}, // Yerevan time must NOT match
		{"missing train", Search{TrainNum: "803"}, 0, false},
	}
	for _, tc := range cases {
		r, ok := findRide(rides, &tc.search)
		if ok != tc.wantOK {
			t.Errorf("%s: ok=%v want %v", tc.name, ok, tc.wantOK)
			continue
		}
		if ok && r.RideNumber != tc.wantNum {
			t.Errorf("%s: got N%d want N%d", tc.name, r.RideNumber, tc.wantNum)
		}
	}
}

func TestParseDirection(t *testing.T) {
	if from, to, ok := parseDirection("tb"); !ok || from != tbilisiCode || to != batumiCode {
		t.Errorf("tb → %s,%s,%v", from, to, ok)
	}
	if from, to, ok := parseDirection("Batumi-Tbilisi"); !ok || from != batumiCode || to != tbilisiCode {
		t.Errorf("Batumi-Tbilisi → %s,%s,%v", from, to, ok)
	}
	if _, _, ok := parseDirection("x"); ok {
		t.Error("x should not parse")
	}
}

func TestParseTarget(t *testing.T) {
	if tm, num, err := parseTarget([]string{"6:00"}); err != nil || tm != "06:00" || num != "" {
		t.Errorf("6:00 → %q %q %v", tm, num, err)
	}
	if tm, num, err := parseTarget([]string{"803"}); err != nil || tm != "" || num != "803" {
		t.Errorf("803 → %q %q %v", tm, num, err)
	}
	if tm, num, err := parseTarget([]string{"N803", "08:00"}); err != nil || tm != "08:00" || num != "803" {
		t.Errorf("N803 08:00 → %q %q %v", tm, num, err)
	}
	if _, _, err := parseTarget([]string{}); err == nil {
		t.Error("empty target should error")
	}
	if _, _, err := parseTarget([]string{"morning"}); err == nil {
		t.Error("junk target should error")
	}
}

// sentMessages captures Telegram sendMessage calls (chat_id → texts) without
// touching the network.
type sentMessages struct {
	mu   sync.Mutex
	byID map[string][]string
}

func (s *sentMessages) RoundTrip(r *http.Request) (*http.Response, error) {
	var body struct {
		ChatID string `json:"chat_id"`
		Text   string `json:"text"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	s.mu.Lock()
	s.byID[body.ChatID] = append(s.byID[body.ChatID], body.Text)
	s.mu.Unlock()
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Header: http.Header{}}, nil
}

func TestCommandsAreChatScoped(t *testing.T) {
	w := newMergeWatcher(t)
	ctx := context.Background()
	st := w.store.(*memStore)
	a, _ := st.AddSearch(ctx, Search{ChatID: "1", FromCode: tbilisiCode, ToCode: batumiCode, Date: "2030-01-02", DepTime: "06:00"})
	b, _ := st.AddSearch(ctx, Search{ChatID: "2", FromCode: batumiCode, ToCode: tbilisiCode, Date: "2030-01-03", TrainNum: "802"})

	if got := w.Handle("1", "cancel", strconv.FormatInt(b.ID, 10)); !strings.Contains(got, "not found") {
		t.Errorf("chat 1 cancelling chat 2's search: %q", got)
	}
	if got := w.Handle("1", "list", ""); !strings.Contains(got, "#"+strconv.FormatInt(a.ID, 10)) || strings.Contains(got, "#"+strconv.FormatInt(b.ID, 10)) {
		t.Errorf("chat 1 list shows wrong searches: %q", got)
	}
	if got := w.Handle("1", "cancel", strconv.FormatInt(a.ID, 10)); !strings.Contains(got, "cancelled") {
		t.Errorf("own cancel: %q", got)
	}
	if got := w.Handle("2", "cancel", "all"); !strings.Contains(got, "Cancelled 1") {
		t.Errorf("cancel all: %q", got)
	}

	_ = w.Handle("1", "start", "")
	_ = w.Handle("1", "stop", "")
	if p, _ := st.Prefs(ctx, "1"); !p.Subscribed || !p.Muted {
		t.Errorf("after /gr_stop prefs = %+v", p)
	}
	_ = w.Handle("1", "heartbeat_off", "")
	if p, _ := st.Prefs(ctx, "1"); !p.HeartbeatOff {
		t.Errorf("after /gr_heartbeat_off prefs = %+v", p)
	}
}

// withSeats serves the real ticket-search fixture with free seats added to
// N804 (the captured response is sold out), so the alert path runs.
func withSeats(t *testing.T, w *Watcher) {
	t.Helper()
	raw, err := os.ReadFile("testdata/response.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc [][]map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, r := range doc[0] {
		if r["rideNumber"] == float64(804) {
			r["availableSeatsClasses"] = []any{map[string]any{
				"availableNumberOfSeats": 3,
				"seatClass":              map[string]any{"code": "E", "name": "Economy"},
				"priceOfSeats":           map[string]any{"amount": 35, "currencyCode": "GEL"},
			}}
		}
	}
	body, _ := json.Marshal(doc)
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { _, _ = rw.Write(body) }))
	t.Cleanup(srv.Close)
	w.cfg.APIEndpoint = srv.URL
}

func TestAlertsReachOwnerChat(t *testing.T) {
	w := newMergeWatcher(t)
	withSeats(t, w)
	sent := &sentMessages{byID: map[string][]string{}}
	w.tg = &tg.Telegram{Token: "test", HTTP: &http.Client{Transport: sent}}
	w.cfg.AlertRepeat = time.Hour
	ctx := context.Background()
	st := w.store.(*memStore)

	date := time.Now().AddDate(0, 0, 1).Format("2006-01-02") // not expired
	for _, chat := range []string{"10", "20", "30"} {
		_ = st.Subscribe(ctx, chat)
	}
	_ = st.SetMuted(ctx, "30", true)
	own, _ := st.AddSearch(ctx, Search{ChatID: "10", FromCode: tbilisiCode, ToCode: batumiCode, Date: date, TrainNum: "804"})
	_, _ = st.AddSearch(ctx, Search{ChatID: "30", FromCode: tbilisiCode, ToCode: batumiCode, Date: date, TrainNum: "804"})

	results := w.checkAll(true)
	if len(results) != 2 {
		t.Fatalf("checked %d searches, want 2", len(results))
	}
	if !results[0].available || results[0].total != 3 {
		t.Fatalf("N804 should have 3 free seats: %+v", results[0])
	}
	if len(sent.byID["10"]) != 1 || !strings.Contains(sent.byID["10"][0], "N804") {
		t.Errorf("owner chat 10 got %q", sent.byID["10"])
	}
	if len(sent.byID["20"]) != 0 || len(sent.byID["30"]) != 0 {
		t.Errorf("non-owner / muted chats got messages: %v", sent.byID)
	}
	// Result and alert time persisted; a second poll within AlertRepeat is quiet.
	got, _ := st.ChatSearches(ctx, "10")
	if got[0].ID != own.ID || !got[0].Available || got[0].LastAlert.IsZero() {
		t.Errorf("persisted state: %+v", got[0])
	}
	w.checkAll(true)
	if len(sent.byID["10"]) != 1 {
		t.Errorf("re-alert within AlertRepeat: %d messages", len(sent.byID["10"]))
	}
}

func TestApplyOverridesRewritesBody(t *testing.T) {
	c := &Config{Passengers: "1", Child: "0", Disabled: "0"}
	r := &request{
		method: "POST",
		url:    "https://gr.com.ge/api/ticket-search",
		body:   `{"startStationCode":"57151","endStationCode":"56014","departureDateFrom":"2026-08-01","routeType":0}`,
	}
	out := applyOverrides(c, r, tbilisiCode, batumiCode, "2026-09-15")
	want := `{"startStationCode":"56014","endStationCode":"57151","departureDateFrom":"2026-09-15","routeType":0}`
	if out.body != want {
		t.Errorf("body = %s\nwant %s", out.body, want)
	}
}
