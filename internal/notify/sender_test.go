package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"jarvis-bot/internal/i18n"
	"jarvis-bot/internal/store"
	"jarvis-bot/internal/tg"
	"jarvis-bot/internal/watch"
)

// fakeTelegram is a Bot API server that records sendMessage calls and can be
// scripted to fail.
type fakeTelegram struct {
	mu    sync.Mutex
	calls []call
	reply func(chatID string, n int) (status int, body string) // n = attempt for this chat (1-based)
	per   map[string]int
}

type call struct {
	at      time.Time
	chatID  string
	text    string
	parse   string
	markup  json.RawMessage
	success bool
}

func newFakeTelegram(t *testing.T) (*fakeTelegram, *tg.Telegram) {
	f := &fakeTelegram{per: map[string]int{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, &tg.Telegram{Token: "T", HTTP: srv.Client(), APIBase: srv.URL}
}

func (f *fakeTelegram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ChatID      string          `json:"chat_id"`
		Text        string          `json:"text"`
		ParseMode   string          `json:"parse_mode"`
		ReplyMarkup json.RawMessage `json:"reply_markup"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	f.per[body.ChatID]++
	n := f.per[body.ChatID]
	status, resp := 200, `{"ok":true,"result":{"message_id":1}}`
	if f.reply != nil {
		if s, b := f.reply(body.ChatID, n); s != 0 {
			status, resp = s, b
		}
	}
	f.calls = append(f.calls, call{at: time.Now(), chatID: body.ChatID, text: body.Text, parse: body.ParseMode,
		markup: body.ReplyMarkup, success: status == 200})
	f.mu.Unlock()
	w.WriteHeader(status)
	_, _ = w.Write([]byte(resp))
}

func (f *fakeTelegram) sent() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []call
	for _, c := range f.calls {
		if c.success {
			out = append(out, c)
		}
	}
	return out
}

// memOutbox applies outcomes like store.Outbox, without Postgres.
type memOutbox struct {
	mu      sync.Mutex
	rows    []*memRow
	blocked map[int64]bool
}

type memRow struct {
	n      store.PendingNotification
	status string
	next   time.Time
}

func (m *memOutbox) add(tgID int64, kind string, watchID *int64, p watch.Payload) {
	raw, _ := json.Marshal(p)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows = append(m.rows, &memRow{status: "pending", n: store.PendingNotification{
		ID: int64(len(m.rows) + 1), UserID: tgID, TelegramID: tgID, Kind: kind, WatchID: watchID, Payload: raw, Lang: "en"}})
}

func (m *memOutbox) Process(ctx context.Context, limit int, handle func(context.Context, store.PendingNotification) store.Outcome) (int, error) {
	m.mu.Lock()
	var due []*memRow
	for _, r := range m.rows {
		if r.status == "pending" && !time.Now().Before(r.next) && len(due) < limit {
			due = append(due, r)
		}
	}
	m.mu.Unlock()
	sent := 0
	for _, r := range due {
		out := handle(ctx, r.n)
		m.mu.Lock()
		switch out.Kind {
		case store.Sent:
			r.status = "sent"
			sent++
		case store.Retry:
			r.n.Attempts++
			r.next = out.At
			if r.n.Attempts >= 5 {
				r.status = "failed"
			}
		case store.Defer:
			r.next = out.At
		case store.Fail:
			r.status = "failed"
		case store.Blocked:
			r.status = "failed"
			if m.blocked == nil {
				m.blocked = map[int64]bool{}
			}
			m.blocked[r.n.UserID] = true
		}
		m.mu.Unlock()
	}
	return sent, nil
}

func (m *memOutbox) pending() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, r := range m.rows {
		if r.status == "pending" {
			n++
		}
	}
	return n
}

// drain flushes until nothing is pending (or the deadline passes).
func drain(t *testing.T, s *Sender, m *memOutbox, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for m.pending() > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d notifications still pending after %s", m.pending(), within)
		}
		if _, err := s.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func msg(text string) watch.Payload {
	return watch.Payload{Msg: i18n.M("gr.warning", "id", 1, "detail", text)}
}

func TestRateLimits(t *testing.T) {
	f, client := newFakeTelegram(t)
	out := &memOutbox{}
	for i := 0; i < 3; i++ {
		out.add(1, "system", nil, msg("same chat"))
	}
	for chat := int64(100); chat < 140; chat++ { // 40 different chats
		out.add(chat, "system", nil, msg("fan-out"))
	}
	drain(t, New(out, client, nil), out, 10*time.Second)

	calls := f.sent()
	if len(calls) != 43 {
		t.Fatalf("sent %d, want 43", len(calls))
	}
	// 1 msg/s per chat.
	var chat1 []time.Time
	for _, c := range calls {
		if c.chatID == "1" {
			chat1 = append(chat1, c.at)
		}
	}
	for i := 1; i < len(chat1); i++ {
		if gap := chat1[i].Sub(chat1[i-1]); gap < PerChatGap-50*time.Millisecond {
			t.Errorf("chat 1 messages %d and %d only %s apart", i-1, i, gap)
		}
	}
	// ≤ 25 msg/s overall: in any 1 s window at most 25 (+1 for the boundary).
	sort.Slice(calls, func(i, j int) bool { return calls[i].at.Before(calls[j].at) })
	for i := range calls {
		n := 0
		for j := i; j < len(calls) && calls[j].at.Sub(calls[i].at) < time.Second; j++ {
			n++
		}
		if n > int(GlobalRate)+1 {
			t.Fatalf("%d messages within 1 s starting at #%d", n, i)
		}
	}
}

func TestRetryAfterHonoured(t *testing.T) {
	f, client := newFakeTelegram(t)
	f.reply = func(chatID string, n int) (int, string) {
		if n == 1 {
			return 429, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 1","parameters":{"retry_after":1}}`
		}
		return 0, ""
	}
	out := &memOutbox{}
	out.add(7, "system", nil, msg("x"))
	out.add(8, "system", nil, msg("y")) // another chat: also waits for the global pause
	drain(t, New(out, client, nil), out, 5*time.Second)

	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) < 3 {
		t.Fatalf("calls %+v", f.calls)
	}
	first := f.calls[0].at
	for _, c := range f.calls[1:] {
		if c.at.Sub(first) < time.Second-50*time.Millisecond {
			t.Fatalf("request %s after the 429, before retry_after (1 s)", c.at.Sub(first))
		}
	}
	for _, r := range out.rows {
		if r.status != "sent" || r.n.Attempts != 0 {
			t.Fatalf("row %d: status %s attempts %d (429 must not count as an attempt)", r.n.ID, r.status, r.n.Attempts)
		}
	}
}

func TestServerErrorsRetryThenFail(t *testing.T) {
	f, client := newFakeTelegram(t)
	f.reply = func(string, int) (int, string) {
		return 502, `{"ok":false,"error_code":502,"description":"Bad Gateway"}`
	}
	out := &memOutbox{}
	out.add(9, "system", nil, msg("z"))
	s := New(out, client, nil)
	clock := time.Now()
	s.now = func() time.Time { return clock }
	for i := 0; i < 5; i++ {
		_, _ = s.Flush(context.Background())
		r := out.rows[0]
		if i < 4 && (r.status != "pending" || !r.next.After(clock)) {
			t.Fatalf("attempt %d: status %s next %s", i+1, r.status, r.next)
		}
		r.next = time.Time{} // make it due again without waiting out the backoff
		clock = clock.Add(time.Minute)
	}
	if out.rows[0].status != "failed" || len(f.calls) != 5 {
		t.Fatalf("after 5 failures: status %s, %d calls", out.rows[0].status, len(f.calls))
	}
	if backoff(0) != 2*time.Second || backoff(3) != 16*time.Second || backoff(20) != maxBackoff {
		t.Fatal("backoff schedule")
	}
}

func TestBlockedOutcome(t *testing.T) {
	f, client := newFakeTelegram(t)
	f.reply = func(string, int) (int, string) {
		return 403, `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`
	}
	out := &memOutbox{}
	out.add(5, "system", nil, msg("a"))
	_, _ = New(out, client, nil).Flush(context.Background())
	if !out.blocked[5] || out.rows[0].status != "failed" {
		t.Fatalf("403 should block user 5: %+v", out.blocked)
	}
}

func TestAlertRenderingAndButtons(t *testing.T) {
	f, client := newFakeTelegram(t)
	out := &memOutbox{}
	id := int64(42)
	out.add(3, watch.KindAlert, &id, watch.Payload{
		Msg: i18n.M("gr.alert", "id", 42, "train", 804, "from", "Tbilisi", "to", "Batumi", "time", "17:10",
			"date", "2027-01-15", "classes", "Economy: 3 @ 35 GEL", "total", 3),
		Link: "https://gr.com.ge/{lang}/search?x=1", LinkHint: "N804 17:10",
	})
	out.rows[0].n.Lang = "ru"
	_, _ = New(out, client, func() string { return "https://app.example" }).Flush(context.Background())

	c := f.sent()[0]
	if c.parse != "HTML" || !strings.Contains(c.text, "<b>Поиск #42 — появились места!</b>") || !strings.Contains(c.text, "Economy: 3 @ 35 GEL") {
		t.Fatalf("text/parse: %q %q", c.parse, c.text)
	}
	var kb struct {
		Rows [][]map[string]any `json:"inline_keyboard"`
	}
	_ = json.Unmarshal(c.markup, &kb)
	if len(kb.Rows) != 2 || kb.Rows[0][0]["url"] != "https://gr.com.ge/ru/search?x=1" || kb.Rows[0][0]["text"] != "🎟 Купить N804 17:10" ||
		kb.Rows[0][1]["callback_data"] != "stop:42" || kb.Rows[0][1]["text"] != "⏹ Стоп" ||
		kb.Rows[1][0]["web_app"].(map[string]any)["url"] != "https://app.example" {
		t.Fatalf("keyboard %s", c.markup)
	}
}

// Rows queued before T13 have a fixed-language link and no hint.
func TestBookButtonWithoutHint(t *testing.T) {
	f, client := newFakeTelegram(t)
	out := &memOutbox{}
	id := int64(7)
	out.add(3, watch.KindAlert, &id, watch.Payload{Msg: i18n.M("gr.result.sold_out"), Link: "https://gr.com.ge/en/search?x=1"})
	_, _ = New(out, client, func() string { return "" }).Flush(context.Background())
	var kb struct {
		Rows [][]map[string]any `json:"inline_keyboard"`
	}
	_ = json.Unmarshal(f.sent()[0].markup, &kb)
	if kb.Rows[0][0]["text"] != "🎟 Book" || kb.Rows[0][0]["url"] != "https://gr.com.ge/en/search?x=1" {
		t.Fatalf("keyboard %v", kb.Rows)
	}
}
