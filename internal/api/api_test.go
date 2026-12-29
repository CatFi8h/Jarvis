package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"jarvis-bot/internal/auth"
	"jarvis-bot/internal/gr"
	"jarvis-bot/internal/i18n"
	"jarvis-bot/internal/platform/config"
	grprov "jarvis-bot/internal/providers/gr"
	"jarvis-bot/internal/store"
	"jarvis-bot/internal/store/storetest"
	"jarvis-bot/internal/watch"
	"jarvis-bot/internal/webui"
)

const testToken = "12345:TEST_TOKEN"

func mac(data, key []byte) []byte { m := hmac.New(sha256.New, key); m.Write(data); return m.Sum(nil) }

// tma returns a valid "Authorization: tma …" value for a Telegram user.
func tma(id int64, lang string) string {
	f := map[string]string{
		"auth_date": fmt.Sprint(time.Now().Unix()),
		"user":      fmt.Sprintf(`{"id":%d,"first_name":"U%d","language_code":%q}`, id, id, lang),
	}
	keys := make([]string, 0, len(f))
	for k := range f {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var lines []string
	for _, k := range keys {
		lines = append(lines, k+"="+f[k])
	}
	v := url.Values{}
	for k, x := range f {
		v.Set(k, x)
	}
	v.Set("hash", hex.EncodeToString(mac([]byte(strings.Join(lines, "\n")), mac([]byte(testToken), []byte("WebAppData")))))
	return "tma " + v.Encode()
}

type apiEnv struct {
	t     *testing.T
	srv   *httptest.Server
	s     *Server
	d     *storetest.DB
	users *store.Users
	ws    *store.Watches
	gr    *fixtureGR
}

// fixtureGR serves the real captured gr.com.ge responses; seats on N804 are
// adjustable.
type fixtureGR struct{ seats int }

func (f *fixtureGR) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/schedules" {
		b, _ := os.ReadFile("../providers/gr/testdata/schedules.json")
		_, _ = w.Write(b)
		return
	}
	raw, _ := os.ReadFile("../providers/gr/testdata/response.json")
	var doc [][]map[string]any
	_ = json.Unmarshal(raw, &doc)
	for _, ride := range doc[0] {
		if ride["rideNumber"] == float64(804) && f.seats > 0 {
			ride["availableSeatsClasses"] = []any{map[string]any{"availableNumberOfSeats": f.seats,
				"seatClass": map[string]any{"code": "E", "name": "Economy"}, "priceOfSeats": map[string]any{"amount": 35, "currencyCode": "GEL"}}}
		}
	}
	b, _ := json.Marshal(doc)
	_, _ = w.Write(b)
}

func newAPI(t *testing.T, admins ...int64) *apiEnv {
	t.Helper()
	d := storetest.New(t)
	fx := &fixtureGR{}
	up := httptest.NewServer(fx)
	t.Cleanup(up.Close)

	users := store.NewUsers(d.Pool).WithAdmins(admins)
	watches, settings := store.NewWatches(d.Pool), store.NewSettings(d.Pool)
	_ = settings.Set(context.Background(), "gr.max_rps", 5)
	quotas := auth.NewQuotas(watches, settings)
	prov := grprov.New(config.GR{APIEndpoint: up.URL + "/search", ScheduleEndpoint: up.URL + "/schedules",
		CurlFile: filepath.Join(t.TempDir(), "none"), Passengers: "1", Child: "0", Disabled: "0"})
	sched := watch.NewScheduler(watch.NewRegistry(prov),
		watch.NewPGStore(watches, store.NewPolls(d.Pool), store.NewNotifications(d.Pool)), watch.SettingsFrom{S: settings}, nil)
	app := gr.New(prov, gr.NewDBStore(users, watches, quotas), sched)
	svc := auth.NewService(testToken, users, store.NewSessions(d.Pool), store.NewAudit(d.Pool))
	svc.SecureCookies = false
	s := New(":0", Deps{Auth: svc, GR: app, Check: sched, Users: users, Watches: watches, Reads: store.NewReads(d.Pool),
		Settings: settings, Audit: store.NewAudit(d.Pool), Quotas: quotas, Providers: []string{"gr"},
		AppURL: func() string { return "https://app.example" }, Web: webui.Handler(),
		Ready: func(context.Context) ReadyState {
			return ReadyState{OK: true, DB: "ok", Migrations: "ok", Version: "test"}
		}})
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &apiEnv{t: t, srv: srv, s: s, d: d, users: users, ws: watches, gr: fx}
}

// call performs a request as Telegram user `as` (0 = anonymous), validates
// the response against openapi.yaml, and decodes it.
func (e *apiEnv) call(method, path string, as int64, body any) (int, map[string]any) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if as != 0 {
		req.Header.Set("Authorization", tma(as, "en"))
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	validateResponse(e.t, method, path, res.StatusCode, raw)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out
}

func code(m map[string]any) string {
	e, _ := m["error"].(map[string]any)
	c, _ := e["code"].(string)
	return c
}

func (e *apiEnv) mustStatus(want int, method, path string, as int64, body any) map[string]any {
	e.t.Helper()
	got, out := e.call(method, path, as, body)
	if got != want {
		e.t.Fatalf("%s %s = %d, want %d: %v", method, path, got, want, out)
	}
	return out
}

func tomorrow() string { return time.Now().AddDate(0, 0, 1).Format("2006-01-02") }

func TestMeAndMeta(t *testing.T) {
	e := newAPI(t)
	me := e.mustStatus(200, "GET", "/api/v1/me", 11, nil)
	if me["telegram_id"] != float64(11) || obj(me["quota"])["max_active_watches"] != float64(5) {
		t.Fatalf("me %v", me)
	}
	me = e.mustStatus(200, "PATCH", "/api/v1/me", 11, map[string]any{"lang": "ka", "heartbeat_off": true})
	if me["lang"] != "ka" || obj(me["prefs"])["heartbeat_off"] != true {
		t.Fatalf("patched me %v", me)
	}
	if _, out := e.call("PATCH", "/api/v1/me", 11, map[string]any{"lang": "de"}); code(out) != "validation_failed" {
		t.Fatalf("bad lang %v", out)
	}
	if _, out := e.call("PATCH", "/api/v1/me", 11, map[string]any{"nope": 1}); code(out) != "validation_failed" {
		t.Fatalf("unknown field %v", out)
	}
	e.mustStatus(401, "GET", "/api/v1/me", 0, nil)

	e.mustStatus(200, "GET", "/api/v1/meta", 0, nil) // public
	meta := e.mustStatus(200, "GET", "/api/v1/meta", 11, nil)
	if len(meta["directions"].([]any)) != 2 || meta["app_url"] != "https://app.example" || meta["bot_username"] != "" {
		t.Fatalf("meta %v", meta)
	}
	// The picker covers the dates on sale: today .. today+19 (Tbilisi).
	if meta["min_date"] != grprov.Today(time.Now()) || meta["max_date"] != grprov.LastSaleDate(time.Now()) {
		t.Fatalf("date range %v .. %v", meta["min_date"], meta["max_date"])
	}
}

func TestTrains(t *testing.T) {
	e := newAPI(t)
	out := e.mustStatus(200, "GET", "/api/v1/trains?dir=tb&date="+tomorrow(), 12, nil)
	if len(out["trains"].([]any)) == 0 {
		t.Fatalf("trains %v", out)
	}
	if _, b := e.call("GET", "/api/v1/trains?dir=xx&date="+tomorrow(), 12, nil); code(b) != "validation_failed" {
		t.Fatalf("bad dir %v", b)
	}
}

func TestWatchLifecycleAndAuthz(t *testing.T) {
	e := newAPI(t)
	e.gr.seats = 3
	body := map[string]any{"provider": "gr", "params": map[string]any{"dir": "tb", "date": tomorrow(), "train_number": "804"}}
	w := e.mustStatus(201, "POST", "/api/v1/watches", 21, body)
	id := fmt.Sprint(int64(w["id"].(float64)))
	if w["route"] != "Tbilisi→Batumi" || w["available"] != true || !strings.Contains(w["last_result"].(string), "AVAILABLE") ||
		!strings.Contains(w["book_url"].(string), "gr.com.ge/en/search") || !strings.Contains(w["book_url"].(string), "departureDateFrom="+tomorrow()) {
		t.Fatalf("created %v", w)
	}
	// Past the sales window → rejected like a past date.
	far := time.Now().AddDate(0, 0, grprov.SalesWindowDays+2).Format("2006-01-02")
	if _, out := e.call("POST", "/api/v1/watches", 21, map[string]any{"provider": "gr", "params": map[string]any{"dir": "tb", "date": far, "train_number": "804"}}); code(out) != "validation_failed" {
		t.Fatalf("too far %v", out)
	}
	// The booking page follows the reader's language.
	e.mustStatus(200, "PATCH", "/api/v1/me", 21, map[string]any{"lang": "ka"})
	if tr := e.mustStatus(200, "GET", "/api/v1/trains?dir=tb&date="+tomorrow(), 21, nil); !strings.Contains(tr["book_url"].(string), "gr.com.ge/ka/search") {
		t.Fatalf("trains book_url %v", tr["book_url"])
	}
	if _, out := e.call("POST", "/api/v1/watches", 21, body); code(out) != "already_exists" {
		t.Fatalf("duplicate %v", out)
	}
	if _, out := e.call("POST", "/api/v1/watches", 21, map[string]any{"provider": "gr", "params": map[string]any{"dir": "tb", "date": "1999-01-01", "train_number": "804"}}); code(out) != "validation_failed" {
		t.Fatalf("past date %v", out)
	}
	if _, out := e.call("POST", "/api/v1/watches", 21, map[string]any{"provider": "nike", "params": map[string]any{}}); code(out) != "validation_failed" {
		t.Fatalf("disabled provider %v", out)
	}

	list := e.mustStatus(200, "GET", "/api/v1/watches", 21, nil)
	if len(list["items"].([]any)) != 1 || list["next_cursor"] != nil {
		t.Fatalf("list %v", list)
	}
	if obj(list["items"].([]any)[0])["last_checked_at"] == nil {
		t.Fatalf("last_checked_at missing after the first check: %v", list)
	}
	e.mustStatus(200, "GET", "/api/v1/watches/"+id, 21, nil)

	// Another user: every per-watch endpoint is a 404.
	for _, c := range []struct {
		m, p string
		b    any
	}{
		{"GET", "/api/v1/watches/" + id, nil},
		{"PATCH", "/api/v1/watches/" + id, map[string]any{"muted": true}},
		{"DELETE", "/api/v1/watches/" + id, nil},
		{"POST", "/api/v1/watches/" + id + "/check", nil},
		{"GET", "/api/v1/watches/" + id + "/history", nil},
	} {
		if got, out := e.call(c.m, c.p, 22, c.b); got != 404 || code(out) != "not_found" {
			t.Fatalf("user 22 %s %s = %d %v", c.m, c.p, got, out)
		}
	}
	if l := e.mustStatus(200, "GET", "/api/v1/watches", 22, nil); len(l["items"].([]any)) != 0 {
		t.Fatalf("user 22 sees %v", l)
	}

	// Mute, pause, resume, check, delete.
	if w := e.mustStatus(200, "PATCH", "/api/v1/watches/"+id, 21, map[string]any{"muted": true}); w["muted"] != true {
		t.Fatalf("mute %v", w)
	}
	if w := e.mustStatus(200, "PATCH", "/api/v1/watches/"+id, 21, map[string]any{"paused": true}); w["status"] != "paused" {
		t.Fatalf("pause %v", w)
	}
	if _, out := e.call("POST", "/api/v1/watches/"+id+"/check", 21, nil); code(out) != "not_active" {
		t.Fatalf("check paused %v", out)
	}
	e.mustStatus(200, "PATCH", "/api/v1/watches/"+id, 21, map[string]any{"paused": false})
	clk := time.Now().Add(time.Minute) // the refused check above used this user's 1-per-5 s token
	e.s.limits.now = func() time.Time { return clk }
	e.gr.seats = 0
	if w := e.mustStatus(200, "POST", "/api/v1/watches/"+id+"/check", 21, nil); w["available"] != false {
		t.Fatalf("check %v", w)
	}
	// The check endpoint allows 1 request per 5 s per user.
	if got, out := e.call("POST", "/api/v1/watches/"+id+"/check", 21, nil); got != 429 || code(out) != "rate_limited" {
		t.Fatalf("second check %d %v", got, out)
	}
	if _, out := e.call("PATCH", "/api/v1/watches/"+id, 21, map[string]any{"bogus": 1}); code(out) != "validation_failed" {
		t.Fatalf("bad patch %v", out)
	}
	e.mustStatus(204, "DELETE", "/api/v1/watches/"+id, 21, nil)
	if l := e.mustStatus(200, "GET", "/api/v1/watches?status=cancelled", 21, nil); len(l["items"].([]any)) != 1 {
		t.Fatalf("cancelled list %v", l)
	}
	if _, out := e.call("GET", "/api/v1/watches?status=nope", 21, nil); code(out) != "validation_failed" {
		t.Fatalf("bad status %v", out)
	}
}

func TestQuotaAndPagination(t *testing.T) {
	e := newAPI(t)
	_ = store.NewSettings(e.d.Pool).Set(context.Background(), "quota.free.max_active_watches", 3)
	times := []string{"06:00", "08:00", "10:00"}
	for _, tm := range times {
		e.mustStatus(201, "POST", "/api/v1/watches", 31, map[string]any{"provider": "gr", "params": map[string]any{"dir": "tb", "date": tomorrow(), "dep_time": tm}})
	}
	// The settings cache may still say 5; set it on the server's own instance.
	_ = e.s.d.Settings.Set(context.Background(), "quota.free.max_active_watches", 3)
	if got, out := e.call("POST", "/api/v1/watches", 31, map[string]any{"provider": "gr", "params": map[string]any{"dir": "tb", "date": tomorrow(), "dep_time": "12:00"}}); got != 409 || code(out) != "quota_exceeded" {
		t.Fatalf("quota %d %v", got, out)
	}
	p1 := e.mustStatus(200, "GET", "/api/v1/watches?limit=2", 31, nil)
	if len(p1["items"].([]any)) != 2 || p1["next_cursor"] == nil {
		t.Fatalf("page 1 %v", p1)
	}
	p2 := e.mustStatus(200, "GET", "/api/v1/watches?limit=2&cursor="+p1["next_cursor"].(string), 31, nil)
	if len(p2["items"].([]any)) != 1 || p2["next_cursor"] != nil {
		t.Fatalf("page 2 %v", p2)
	}
	if _, out := e.call("GET", "/api/v1/watches?limit=0", 31, nil); code(out) != "validation_failed" {
		t.Fatalf("bad limit %v", out)
	}
}

func TestHistoryAvailabilityNotifications(t *testing.T) {
	e := newAPI(t)
	ctx := context.Background()
	w := e.mustStatus(201, "POST", "/api/v1/watches", 41, map[string]any{"provider": "gr", "params": map[string]any{"dir": "tb", "date": tomorrow(), "train_number": "804"}})
	id := int64(w["id"].(float64))
	target := grprov.TargetKey(grprov.TbilisiCode, grprov.BatumiCode, tomorrow())
	polls := store.NewPolls(e.d.Pool)
	t0 := time.Now().Add(-2 * time.Hour)
	price := 35.0
	_ = polls.InsertSnapshots(ctx, "gr", target, t0, []store.Snapshot{{TrainNo: "804", DepTime: "17:10", SeatClass: "Economy", FreeSeats: 3, Price: &price},
		{TrainNo: "804", DepTime: "17:10", SeatClass: "First", FreeSeats: 1}, {TrainNo: "202", DepTime: "00:45", SeatClass: "Econom", FreeSeats: 1}})
	_ = polls.InsertSnapshots(ctx, "gr", target, t0.Add(time.Hour), []store.Snapshot{{TrainNo: "804", DepTime: "17:10", SeatClass: "Economy", FreeSeats: 0}})

	h := e.mustStatus(200, "GET", fmt.Sprintf("/api/v1/watches/%d/history", id), 41, nil)
	series := h["series"].([]any)
	if len(series) != 2 || obj(series[0])["class"] != "Economy" || len(obj(series[0])["points"].([]any)) != 2 {
		t.Fatalf("history %v", h)
	}
	if h["last_polled_at"] == nil || len(h["alerts"].([]any)) != 0 {
		t.Fatalf("history meta %v", h)
	}
	if _, out := e.call("GET", fmt.Sprintf("/api/v1/watches/%d/history?from=garbage", id), 41, nil); code(out) != "validation_failed" {
		t.Fatalf("bad from %v", out)
	}

	av := e.mustStatus(200, "GET", "/api/v1/availability?dir=tb&from="+time.Now().Format("2006-01-02")+"&to="+tomorrow(), 41, nil)
	if len(av["dates"].([]any)) != 2 {
		t.Fatalf("dates %v", av)
	}
	cells := map[string][]any{}
	for _, tr := range av["trains"].([]any) {
		cells[obj(tr)["train_no"].(string)] = obj(tr)["free"].([]any)
	}
	// N804 tomorrow: Economy now 0 + First 1 = 1; today unknown.
	if cells["804"][0] != nil || cells["804"][1] != float64(1) || cells["202"][1] != float64(1) {
		t.Fatalf("availability %v", av)
	}
	if _, out := e.call("GET", "/api/v1/availability?dir=tb&from=2030-01-01&to=2030-06-01", 41, nil); code(out) != "validation_failed" {
		t.Fatalf("range too long %v", out)
	}

	u, _ := e.users.ByTelegramID(ctx, 41)
	_ = e.users.SetLang(ctx, u.ID, "ru")
	_, _ = store.NewNotifications(e.d.Pool).Insert(ctx, u.ID, &id, "system", watch.Payload{Msg: i18n.M("gr.duplicate", "id", id)})
	n := e.mustStatus(200, "GET", "/api/v1/notifications", 41, nil)
	items := n["items"].([]any)
	if len(items) != 1 || !strings.Contains(obj(items[0])["text"].(string), "Вы уже следите") {
		t.Fatalf("notifications %v", n)
	}
}

func TestAdmin(t *testing.T) {
	e := newAPI(t, 900)
	ctx := context.Background()
	e.mustStatus(200, "GET", "/api/v1/me", 900, nil) // creates the admin
	e.mustStatus(201, "POST", "/api/v1/watches", 50, map[string]any{"provider": "gr", "params": map[string]any{"dir": "bt", "date": tomorrow(), "dep_time": "07:00"}})

	adminPaths := []struct {
		m, p string
		b    any
	}{
		{"GET", "/api/v1/admin/stats", nil}, {"GET", "/api/v1/admin/users", nil},
		{"PATCH", "/api/v1/admin/users/1", map[string]any{"plan": "free"}}, {"GET", "/api/v1/admin/watches", nil},
		{"GET", "/api/v1/admin/poll-runs", nil}, {"GET", "/api/v1/admin/settings", nil},
		{"PUT", "/api/v1/admin/settings", map[string]any{"alert_repeat": "15m"}}, {"GET", "/api/v1/admin/audit", nil},
		{"GET", "/api/v1/admin/users/1/notifications", nil}, {"POST", "/api/v1/admin/watches/cancel", map[string]any{"ids": []int{1}}},
		{"GET", "/api/v1/admin/poll-errors", nil}, {"POST", "/api/v1/admin/broadcast", map[string]any{"text": "hi"}},
	}
	for _, c := range adminPaths {
		if got, out := e.call(c.m, c.p, 50, c.b); got != 403 || code(out) != "forbidden" {
			t.Fatalf("normal user %s %s = %d %v", c.m, c.p, got, out)
		}
	}

	st := e.mustStatus(200, "GET", "/api/v1/admin/stats", 900, nil)
	if obj(st["users"])["total"] != float64(2) || obj(st["active_watches"])["gr"] != float64(1) || len(st["polls_per_hour"].([]any)) == 0 {
		t.Fatalf("stats %v", st)
	}
	if app := obj(st["app"]); app["version"] != "dev" || app["started_at"] == nil {
		t.Fatalf("app info %v", app)
	}
	k := obj(st["kpis"])
	if obj(k["users"])["value"] != float64(2) || obj(k["new_7d"])["prev"] != float64(0) || obj(k["active_watches"])["prev"] != nil {
		t.Fatalf("kpis %v", k)
	}
	top := st["top_targets"].([]any)
	if len(top) != 1 || obj(top[0])["label"] != "Batumi→Tbilisi" || obj(top[0])["date"] != tomorrow() || obj(top[0])["count"] != float64(1) {
		t.Fatalf("top targets %v", top)
	}
	if pc := obj(st["providers"].([]any)[0]); pc["name"] != "gr" || pc["last_ok"] == nil || pc["polls_1h"] == float64(0) {
		t.Fatalf("provider card %v", pc)
	}
	us := e.mustStatus(200, "GET", "/api/v1/admin/users?q=50", 900, nil)
	items := us["items"].([]any)
	if len(items) != 1 || obj(items[0])["active_watches"] != float64(1) {
		t.Fatalf("users q %v", us)
	}
	uid := fmt.Sprint(int64(obj(items[0])["id"].(float64)))
	if u := e.mustStatus(200, "PATCH", "/api/v1/admin/users/"+uid, 900, map[string]any{"banned": true, "reason": "test"}); u["banned_at"] == nil {
		t.Fatalf("ban %v", u)
	}
	if got, out := e.call("GET", "/api/v1/watches", 50, nil); got != 403 || code(out) != "account_banned" {
		t.Fatalf("banned user %d %v", got, out)
	}
	e.mustStatus(200, "PATCH", "/api/v1/admin/users/"+uid, 900, map[string]any{"banned": false, "role": "admin"})
	if _, out := e.call("PATCH", "/api/v1/admin/users/"+uid, 900, map[string]any{"plan": "gold"}); code(out) != "validation_failed" {
		t.Fatalf("bad plan %v", out)
	}
	me, _ := e.users.ByTelegramID(ctx, 900)
	if _, out := e.call("PATCH", fmt.Sprintf("/api/v1/admin/users/%d", me.ID), 900, map[string]any{"role": "user"}); code(out) != "validation_failed" {
		t.Fatalf("self-demote %v", out)
	}
	e.mustStatus(404, "PATCH", "/api/v1/admin/users/99999", 900, map[string]any{"plan": "free"})

	aw := e.mustStatus(200, "GET", "/api/v1/admin/watches?status=active&provider=gr&date="+tomorrow()+"&user_id="+uid, 900, nil)
	if len(aw["items"].([]any)) != 1 || obj(aw["items"].([]any)[0])["telegram_id"] != float64(50) {
		t.Fatalf("admin watches %v", aw)
	}
	if aw := e.mustStatus(200, "GET", "/api/v1/admin/watches?date=2001-01-01", 900, nil); len(aw["items"].([]any)) != 0 {
		t.Fatalf("date filter %v", aw)
	}
	e.mustStatus(400, "GET", "/api/v1/admin/watches?date=tomorrow", 900, nil)
	wid := int64(obj(aw["items"].([]any)[0])["id"].(float64))
	e.mustStatus(404, "GET", "/api/v1/admin/users/99999/notifications", 900, nil)
	if pr := e.mustStatus(200, "GET", "/api/v1/admin/poll-runs?provider=gr&ok=true", 900, nil); len(pr["items"].([]any)) == 0 {
		t.Fatalf("poll runs %v", pr)
	}
	if _, err := e.d.Pool.Exec(ctx, `DELETE FROM app_settings WHERE key = 'nike.check_interval'`); err != nil {
		t.Fatal(err)
	}
	set := e.mustStatus(200, "PUT", "/api/v1/admin/settings", 900, map[string]any{"gr.check_interval": "90s", "quota.free.max_active_watches": 7})
	found := 0
	for _, it := range set["items"].([]any) {
		x := obj(it)
		switch x["key"] {
		case "gr.check_interval":
			if x["value"] == "90s" && x["default"] == "60s" && x["min"] == "1m" && x["type"] == "duration" && obj(x["updated_by"])["user_id"] == float64(me.ID) {
				found++
			}
		case "quota.free.max_active_watches":
			if x["value"] == float64(7) && x["min"] == float64(1) && x["max"] == float64(1000) {
				found++
			}
		case "nike.check_interval": // not seeded: default only
			if x["value"] == nil && x["updated_at"] == nil && x["default"] == "10m" {
				found++
			}
		}
	}
	if found != 3 {
		t.Fatalf("settings %v", set)
	}
	for _, bad := range []map[string]any{{"gr.check_interval": "5s"}, {"no.such.key": 1}, {"gr.max_rps": "fast"}, {"heartbeat_every": "1m"}} {
		if _, out := e.call("PUT", "/api/v1/admin/settings", 900, bad); code(out) != "validation_failed" {
			t.Fatalf("bad setting %v accepted: %v", bad, out)
		}
	}
	if pe := e.mustStatus(200, "GET", "/api/v1/admin/poll-errors?hours=1", 900, nil); pe["hours"] != float64(1) {
		t.Fatalf("poll errors %v", pe)
	}
	e.mustStatus(400, "GET", "/api/v1/admin/poll-errors?hours=0", 900, nil)

	// Bulk cancel: only live watches change; a repeat is a no-op.
	if c := e.mustStatus(200, "POST", "/api/v1/admin/watches/cancel", 900, map[string]any{"ids": []int64{wid, 99999}, "reason": "cleanup"}); len(c["cancelled"].([]any)) != 1 {
		t.Fatalf("cancel %v", c)
	}
	if c := e.mustStatus(200, "POST", "/api/v1/admin/watches/cancel", 900, map[string]any{"ids": []int64{wid}}); len(c["cancelled"].([]any)) != 0 {
		t.Fatalf("re-cancel %v", c)
	}
	e.mustStatus(400, "POST", "/api/v1/admin/watches/cancel", 900, map[string]any{"ids": []int64{}})

	// Broadcast: preview counts, send queues one system notification per reachable user.
	if b := e.mustStatus(200, "POST", "/api/v1/admin/broadcast", 900, map[string]any{"text": "Maintenance <tonight>", "dry_run": true}); b["recipients"] != float64(2) || b["queued"] != false {
		t.Fatalf("broadcast preview %v", b)
	}
	if b := e.mustStatus(200, "POST", "/api/v1/admin/broadcast", 900, map[string]any{"text": "x", "lang": "ru", "dry_run": true}); b["recipients"] != float64(0) {
		t.Fatalf("broadcast ru preview %v", b)
	}
	if b := e.mustStatus(200, "POST", "/api/v1/admin/broadcast", 900, map[string]any{"text": "Maintenance <tonight>"}); b["recipients"] != float64(2) || b["queued"] != true {
		t.Fatalf("broadcast %v", b)
	}
	e.mustStatus(400, "POST", "/api/v1/admin/broadcast", 900, map[string]any{"text": "  "})
	e.mustStatus(400, "POST", "/api/v1/admin/broadcast", 900, map[string]any{"text": "x", "lang": "de"})
	n := e.mustStatus(200, "GET", "/api/v1/notifications", 50, nil)
	if first := obj(n["items"].([]any)[0]); first["kind"] != "system" || first["text"] != "📢 Maintenance <tonight>" {
		t.Fatalf("broadcast notification %v", first)
	}
	if n := e.mustStatus(200, "GET", "/api/v1/admin/users/"+uid+"/notifications", 900, nil); len(n["items"].([]any)) != 1 || obj(n["items"].([]any)[0])["kind"] != "system" {
		t.Fatalf("admin user notifications %v", n)
	}

	// Every mutation is in the audit log with its actor.
	au := e.mustStatus(200, "GET", "/api/v1/admin/audit?limit=100", 900, nil)
	acts := map[string]bool{}
	for _, it := range au["items"].([]any) {
		x := obj(it)
		acts[x["action"].(string)] = true
		if x["action"] != "user.promote_admin" && x["action"] != "auth.login" && x["actor_user_id"] != float64(me.ID) {
			t.Fatalf("audit entry without the admin as actor: %v", x)
		}
	}
	for _, a := range []string{"user.ban", "user.unban", "user.role", "settings.update", "user.promote_admin", "watch.cancel_bulk", "broadcast.send"} {
		if !acts[a] {
			t.Fatalf("audit lacks %s: %v", a, acts)
		}
	}
	f := e.mustStatus(200, "GET", fmt.Sprintf("/api/v1/admin/audit?action=user.&actor=%d", me.ID), 900, nil)
	for _, it := range f["items"].([]any) {
		if x := obj(it); !strings.HasPrefix(x["action"].(string), "user.") || x["actor_name"] == nil {
			t.Fatalf("audit filter %v", x)
		}
	}
	if len(f["items"].([]any)) < 3 {
		t.Fatalf("audit filter found %v", f)
	}
}

func TestMiddleware(t *testing.T) {
	e := newAPI(t)
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/me", nil)
	req.Header.Set("Authorization", tma(60, "en"))
	req.Header.Set("X-Request-ID", "abc123")
	res, _ := http.DefaultClient.Do(req)
	res.Body.Close()
	h := res.Header
	if h.Get("X-Request-ID") != "abc123" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" || h.Get("Cache-Control") != "no-store" {
		t.Fatalf("headers %v", h)
	}
	// The Mini App itself stays frameable (Telegram Web embeds it).
	res, _ = http.Get(e.srv.URL + "/")
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	// (CI builds Go without the SPA: then webui serves its "not built" page.)
	if res.StatusCode != 200 || res.Header.Get("X-Frame-Options") != "" || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") || len(b) == 0 {
		t.Fatalf("static %d %v", res.StatusCode, res.Header)
	}
	// Body limit.
	big := map[string]any{"lang": strings.Repeat("x", 70<<10)}
	if got, out := e.call("PATCH", "/api/v1/me", 60, big); got != 413 || code(out) != "body_too_large" {
		t.Fatalf("big body %d %v", got, out)
	}
	// Unknown API path → JSON 404.
	r2, _ := http.Get(e.srv.URL + "/api/v1/nope")
	if r2.StatusCode != 404 {
		t.Fatalf("unknown path %d", r2.StatusCode)
	}
	r2.Body.Close()
	// General per-user limit: burst 40, then 429.
	e.s.limits.now = func() time.Time { return time.Unix(1_800_000_000, 0) } // freeze refill
	limited := false
	for i := 0; i < 45; i++ {
		got, _ := e.call("GET", "/api/v1/me", 61, nil)
		if got == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("no 429 after 45 requests at a frozen clock")
	}
}

func TestPanicRecovery(t *testing.T) {
	h := requestID(recoverer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") })))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/x", nil))
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), `"internal"`) {
		t.Fatalf("panic → %d %s", rec.Code, rec.Body)
	}
}

func TestReadyzOnAPIServer(t *testing.T) {
	e := newAPI(t)
	res, err := http.Get(e.srv.URL + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("readyz %d", res.StatusCode)
	}
}
