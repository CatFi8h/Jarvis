package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"jarvis-bot/internal/store"
	"jarvis-bot/internal/store/storedb"
	"jarvis-bot/internal/tg"
)

type fakeUsers struct {
	mu      sync.Mutex
	byTG    map[int64]*store.User
	upserts []string
	unblock []int64
}

func newFakeUsers() *fakeUsers { return &fakeUsers{byTG: map[int64]*store.User{}} }

func (f *fakeUsers) UpsertFromTelegram(_ context.Context, tgID int64, username, firstName, lang string) (store.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.upserts = append(f.upserts, username+"/"+firstName+"/"+lang)
	u, ok := f.byTG[tgID]
	if !ok {
		u = &store.User{ID: tgID * 10, TelegramID: tgID, Lang: store.NormalizeLang(lang)}
		f.byTG[tgID] = u
	}
	return *u, nil
}
func (f *fakeUsers) ByTelegramID(_ context.Context, tgID int64) (store.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.byTG[tgID]; ok {
		return *u, nil
	}
	return store.User{}, store.ErrNotFound
}
func (f *fakeUsers) SetLang(_ context.Context, id int64, lang string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range f.byTG {
		if u.ID == id {
			u.Lang = lang
		}
	}
	return nil
}
func (f *fakeUsers) Unblock(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unblock = append(f.unblock, id)
	return nil
}

type fakeWatches struct {
	mu        sync.Mutex
	owner     map[int64]int64 // watch id → user id
	cancelled map[int64]bool
}

func (f *fakeWatches) Get(_ context.Context, userID, id int64) (store.Watch, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.owner[id] != userID {
		return store.Watch{}, store.ErrNotFound
	}
	status := store.StatusActive
	if f.cancelled[id] {
		status = store.StatusCancelled
	}
	return store.Watch{Watch: storedb.Watch{ID: id, UserID: userID, Status: status}}, nil
}
func (f *fakeWatches) Cancel(_ context.Context, userID, id int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.owner[id] != userID || f.cancelled[id] {
		return false, nil
	}
	f.cancelled[id] = true
	return true, nil
}

// apiRecorder is a fake Bot API recording method calls.
type apiRecorder struct {
	mu    sync.Mutex
	calls []apiCall
}

type apiCall struct {
	method string
	body   map[string]any
}

func (r *apiRecorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(req.Body).Decode(&body)
	r.mu.Lock()
	r.calls = append(r.calls, apiCall{method: req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:], body: body})
	r.mu.Unlock()
	_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
}

func (r *apiRecorder) find(method string) []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []map[string]any
	for _, c := range r.calls {
		if c.method == method {
			out = append(out, c.body)
		}
	}
	return out
}

func newTestBot(t *testing.T) (*Bot, *fakeUsers, *fakeWatches, *apiRecorder) {
	rec := &apiRecorder{}
	srv := httptest.NewServer(rec)
	t.Cleanup(srv.Close)
	users := newFakeUsers()
	watches := &fakeWatches{owner: map[int64]int64{}, cancelled: map[int64]bool{}}
	b := &Bot{tg: &tg.Telegram{Token: "T", HTTP: &http.Client{Timeout: 5 * time.Second}, APIBase: srv.URL},
		users: users, watches: watches, commands: map[string]Commands{}}
	b.webURL.Store("")
	return b, users, watches, rec
}

func TestRecordUser(t *testing.T) {
	cases := []struct {
		name     string
		msg      tg.Message
		upserts  int
		wantLang string
	}{
		{"private chat", tg.Message{ChatID: "42", From: tg.User{ID: 42, Username: "ann", FirstName: "Ann", LanguageCode: "ru"}}, 1, "ru"},
		{"group chat", tg.Message{ChatID: "-100123", From: tg.User{ID: 42, LanguageCode: "ka"}}, 0, "ka"},
		{"no sender", tg.Message{ChatID: "42"}, 0, "en"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, users, _, _ := newTestBot(t)
			if got := b.recordUser(tc.msg); got != tc.wantLang {
				t.Fatalf("lang %q, want %q", got, tc.wantLang)
			}
			if len(users.upserts) != tc.upserts {
				t.Fatalf("upserts = %v, want %d", users.upserts, tc.upserts)
			}
		})
	}
}

func TestRecordUserUnblocks(t *testing.T) {
	b, users, _, _ := newTestBot(t)
	now := time.Now()
	users.byTG[7] = &store.User{ID: 70, TelegramID: 7, Lang: "en", BlockedBotAt: &now}
	b.recordUser(tg.Message{ChatID: "7", From: tg.User{ID: 7}})
	if len(users.unblock) != 1 || users.unblock[0] != 70 {
		t.Fatalf("unblock calls %v", users.unblock)
	}
}

func TestStopButtonChecksOwner(t *testing.T) {
	b, users, watches, rec := newTestBot(t)
	users.byTG[1] = &store.User{ID: 10, TelegramID: 1, Lang: "ru"}
	users.byTG[2] = &store.User{ID: 20, TelegramID: 2, Lang: "en"}
	watches.owner[5] = 10 // watch 5 belongs to user 1

	// User 2 presses Stop on a forwarded/forged button for watch 5: refused.
	b.onCallback(tg.Callback{ID: "c1", From: tg.User{ID: 2}, ChatID: "2", MessageID: 9, Data: "stop:5"})
	if watches.cancelled[5] {
		t.Fatal("another user cancelled the watch")
	}
	if a := rec.find("answerCallbackQuery"); len(a) != 1 || a[0]["text"] != "This watch is no longer active." {
		t.Fatalf("answer %v", a)
	}
	if len(rec.find("editMessageText")) != 0 {
		t.Fatal("message edited for a refused stop")
	}

	// The owner presses it: cancelled, answered and the alert edited (in Russian).
	b.onCallback(tg.Callback{ID: "c2", From: tg.User{ID: 1}, ChatID: "1", MessageID: 9, Data: "stop:5"})
	if !watches.cancelled[5] {
		t.Fatal("owner's stop didn't cancel")
	}
	edits := rec.find("editMessageText")
	if len(edits) != 1 || edits[0]["text"] != "⏹ Остановлено — отслеживание #5 отменено." || edits[0]["message_id"] != float64(9) {
		t.Fatalf("edit %v", edits)
	}
	// Pressing again: already stopped.
	b.onCallback(tg.Callback{ID: "c3", From: tg.User{ID: 1}, ChatID: "1", MessageID: 9, Data: "stop:5"})
	if a := rec.find("answerCallbackQuery"); a[len(a)-1]["text"] != "Это отслеживание уже неактивно." {
		t.Fatalf("second press answer %v", a[len(a)-1])
	}
}

func TestLangCommandAndPicker(t *testing.T) {
	b, users, _, rec := newTestBot(t)
	b.dispatch(tg.Message{ChatID: "3", From: tg.User{ID: 3, LanguageCode: "en"}, Cmd: "/lang", Args: "ka"})
	if users.byTG[3].Lang != "ka" {
		t.Fatalf("lang %q", users.byTG[3].Lang)
	}
	sends := rec.find("sendMessage")
	if sends[len(sends)-1]["text"] != "✅ ენა: ქართული" {
		t.Fatalf("reply %v", sends[len(sends)-1])
	}
	// /help now answers in Georgian.
	b.dispatch(tg.Message{ChatID: "3", From: tg.User{ID: 3}, Cmd: "/help"})
	sends = rec.find("sendMessage")
	if !strings.Contains(sends[len(sends)-1]["text"].(string), "Jarvis ბოტი") {
		t.Fatalf("help %v", sends[len(sends)-1]["text"])
	}
	// Picker button.
	b.onCallback(tg.Callback{ID: "x", From: tg.User{ID: 3}, ChatID: "3", MessageID: 2, Data: "lang:ru"})
	if users.byTG[3].Lang != "ru" {
		t.Fatalf("after picker lang %q", users.byTG[3].Lang)
	}
}

func TestCommandMenusPerLanguage(t *testing.T) {
	b, _, _, rec := newTestBot(t)
	b.commands["gr"] = nil // only presence matters for the menu
	b.setCommandMenus(context.Background())
	got := rec.find("setMyCommands")
	if len(got) != 4 { // default + en, ru, ka
		t.Fatalf("setMyCommands calls %d", len(got))
	}
	ru := got[2]
	if ru["language_code"] != "ru" || ru["commands"].([]any)[0].(map[string]any)["description"] != "Начало и приветствие" {
		t.Fatalf("ru menu %v", ru)
	}
}
