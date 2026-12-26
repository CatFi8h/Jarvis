package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	neturl "net/url"
	"strings"
	"testing"
	"time"

	"jarvis-bot/internal/store"
	"jarvis-bot/internal/store/storetest"
)

type env struct {
	srv      *httptest.Server
	svc      *Service
	users    *store.Users
	sessions *store.Sessions
	d        *storetest.DB
}

// newEnv serves the auth routes plus a protected POST /mutate and an admin
// GET /admin, over a test schema.
func newEnv(t *testing.T, admins ...int64) *env {
	t.Helper()
	d := storetest.New(t)
	users := store.NewUsers(d.Pool).WithAdmins(admins)
	sessions := store.NewSessions(d.Pool)
	svc := NewService(testToken, users, sessions, store.NewAudit(d.Pool))
	svc.SecureCookies = false // httptest is plain http; the Secure flag is checked separately
	mux := http.NewServeMux()
	svc.Routes(mux)
	mux.Handle("POST /mutate", svc.Middleware(RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := FromContext(r.Context())
		writeJSON(w, p)
	}))))
	mux.Handle("GET /admin", svc.Middleware(RequireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]bool{"ok": true})
	}))))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &env{srv: srv, svc: svc, users: users, sessions: sessions, d: d}
}

func (e *env) client() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

func do(t *testing.T, c *http.Client, method, url string, body any, hdr map[string]string) (int, map[string]any) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, url, rd)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func errCode(m map[string]any) string {
	e, _ := m["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

func initData(id int64, name string) string {
	return SignInitData(testToken, map[string]string{
		"auth_date": fmt.Sprint(time.Now().Unix()),
		"user":      fmt.Sprintf(`{"id":%d,"first_name":%q,"language_code":"ru"}`, id, name),
	})
}

func TestWebAppLoginSessionAndCSRF(t *testing.T) {
	e := newEnv(t)
	c := e.client()

	code, body := do(t, c, "POST", e.srv.URL+"/api/v1/auth/telegram-webapp", map[string]string{"init_data": initData(100, "Ann")}, nil)
	if code != 200 {
		t.Fatalf("login %d %v", code, body)
	}
	csrf, _ := body["csrf_token"].(string)
	user, _ := body["user"].(map[string]any)
	if csrf == "" || user["telegram_id"] != float64(100) || user["lang"] != "ru" || user["role"] != "user" || user["plan"] != "free" {
		t.Fatalf("login body %v", body)
	}

	// /me with the cookie.
	if code, me := do(t, c, "GET", e.srv.URL+"/api/v1/me", nil, nil); code != 200 || me["first_name"] != "Ann" {
		t.Fatalf("me %d %v", code, me)
	}
	// Cookie mutation without / with a wrong / with the right CSRF header.
	if code, b := do(t, c, "POST", e.srv.URL+"/mutate", nil, nil); code != 403 || errCode(b) != CodeCSRF {
		t.Fatalf("no csrf: %d %v", code, b)
	}
	if code, b := do(t, c, "POST", e.srv.URL+"/mutate", nil, map[string]string{CSRFHeader: "nope"}); code != 403 || errCode(b) != CodeCSRF {
		t.Fatalf("wrong csrf: %d %v", code, b)
	}
	if code, _ := do(t, c, "POST", e.srv.URL+"/mutate", nil, map[string]string{CSRFHeader: csrf}); code != 200 {
		t.Fatalf("right csrf: %d", code)
	}
	// tma-header requests are exempt from CSRF.
	if code, _ := do(t, http.DefaultClient, "POST", e.srv.URL+"/mutate", nil, map[string]string{"Authorization": "tma " + initData(100, "Ann")}); code != 200 {
		t.Fatalf("tma mutation: %d", code)
	}
	if code, b := do(t, http.DefaultClient, "POST", e.srv.URL+"/mutate", nil, map[string]string{"Authorization": "tma garbage"}); code != 401 || errCode(b) != CodeBadSignature {
		t.Fatalf("bad tma: %d %v", code, b)
	}
	if code, b := do(t, http.DefaultClient, "GET", e.srv.URL+"/api/v1/me", nil, nil); code != 401 || errCode(b) != CodeUnauthorized {
		t.Fatalf("anonymous me: %d %v", code, b)
	}

	// The DB stores only SHA-256(token): never the cookie value itself.
	u, _ := neturl.Parse(e.srv.URL)
	var tok string
	for _, ck := range c.Jar.Cookies(u) {
		if ck.Name == SessionCookie {
			tok = ck.Value
		}
	}
	if tok == "" {
		t.Fatal("no session cookie")
	}
	var stored []byte
	var plainHits int
	_ = e.d.Pool.QueryRow(context.Background(), "SELECT token_hash FROM sessions").Scan(&stored)
	_ = e.d.Pool.QueryRow(context.Background(),
		"SELECT count(*) FROM sessions WHERE encode(token_hash,'escape') LIKE '%'||$1||'%' OR user_agent LIKE '%'||$1||'%'", tok).Scan(&plainHits)
	want := sha256.Sum256([]byte(tok))
	if !bytes.Equal(stored, want[:]) || plainHits != 0 {
		t.Fatalf("stored %x, want sha256 of the cookie; plaintext hits %d", stored, plainHits)
	}

	// Logout: session gone, cookie no longer works. (Logout is a cookie
	// mutation, so it needs the CSRF header too.)
	if code, _ := do(t, c, "POST", e.srv.URL+"/api/v1/auth/logout", nil, map[string]string{CSRFHeader: csrf}); code != 200 {
		t.Fatalf("logout %d", code)
	}
	var n int
	_ = e.d.Pool.QueryRow(context.Background(), "SELECT count(*) FROM sessions").Scan(&n)
	if n != 0 {
		t.Fatalf("%d sessions after logout", n)
	}
	if code, _ := do(t, c, "GET", e.srv.URL+"/api/v1/me", nil, nil); code != 401 {
		t.Fatalf("me after logout %d", code)
	}

	// Login and logout are audited.
	entries, _ := store.NewAudit(e.d.Pool).Recent(context.Background(), 10)
	got := map[string]bool{}
	for _, a := range entries {
		got[a.Action] = true
	}
	if !got["auth.login"] || !got["auth.logout"] {
		t.Fatalf("audit %v", got)
	}
}

func TestSessionExpiryAndSliding(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	if code, _ := do(t, c, "POST", e.srv.URL+"/api/v1/auth/telegram-webapp", map[string]string{"init_data": initData(5, "Bo")}, nil); code != 200 {
		t.Fatal("login")
	}
	ctx := context.Background()
	expiry := func() time.Time {
		var exp time.Time
		_ = e.d.Pool.QueryRow(ctx, "SELECT expires_at FROM sessions").Scan(&exp)
		return exp
	}
	first := expiry()
	// 2 days later the expiry slides forward.
	e.svc.now = func() time.Time { return time.Now().Add(48 * time.Hour) }
	if code, _ := do(t, c, "GET", e.srv.URL+"/api/v1/me", nil, nil); code != 200 {
		t.Fatal("me")
	}
	if !expiry().After(first.Add(47 * time.Hour)) {
		t.Fatalf("expiry did not slide: %s → %s", first, expiry())
	}
	// Past expiry → 401 session_expired, row deleted by the cleanup query.
	e.svc.now = func() time.Time { return time.Now().Add(80 * 24 * time.Hour) }
	if code, b := do(t, c, "GET", e.srv.URL+"/api/v1/me", nil, nil); code != 401 || errCode(b) != CodeSessionExpired {
		t.Fatalf("expired: %d %v", code, b)
	}
	_, _ = e.d.Pool.Exec(ctx, "INSERT INTO sessions (token_hash, user_id, expires_at) SELECT $1, id, now() - interval '1 day' FROM users LIMIT 1", HashToken("old"))
	if n, err := e.sessions.DeleteExpired(ctx); err != nil || n != 1 {
		t.Fatalf("cleanup deleted %d (%v)", n, err)
	}
}

func TestBannedUserRejected(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	if code, _ := do(t, c, "POST", e.srv.URL+"/api/v1/auth/telegram-webapp", map[string]string{"init_data": initData(9, "Cy")}, nil); code != 200 {
		t.Fatal("login")
	}
	ctx := context.Background()
	u, _ := e.users.ByTelegramID(ctx, 9)
	if err := e.users.Ban(ctx, nil, u.ID, "spam"); err != nil {
		t.Fatal(err)
	}
	if code, b := do(t, c, "GET", e.srv.URL+"/api/v1/me", nil, nil); code != 403 || errCode(b) != CodeBanned {
		t.Fatalf("banned cookie: %d %v", code, b)
	}
	if code, b := do(t, http.DefaultClient, "GET", e.srv.URL+"/api/v1/me", nil, map[string]string{"Authorization": "tma " + initData(9, "Cy")}); code != 403 || errCode(b) != CodeBanned {
		t.Fatalf("banned tma: %d %v", code, b)
	}
	if code, b := do(t, e.client(), "POST", e.srv.URL+"/api/v1/auth/telegram-webapp", map[string]string{"init_data": initData(9, "Cy")}, nil); code != 403 || errCode(b) != CodeBanned {
		t.Fatalf("banned login: %d %v", code, b)
	}
	_ = e.users.Unban(ctx, nil, u.ID)
	if code, _ := do(t, c, "GET", e.srv.URL+"/api/v1/me", nil, nil); code != 200 {
		t.Fatalf("after unban: %d", code)
	}
	entries, _ := store.NewAudit(e.d.Pool).Recent(ctx, 10)
	acts := map[string]bool{}
	for _, a := range entries {
		acts[a.Action] = true
	}
	if !acts["user.ban"] || !acts["user.unban"] {
		t.Fatalf("ban/unban not audited: %v", acts)
	}
}

func TestLoginWidgetAndAdminBootstrap(t *testing.T) {
	e := newEnv(t, 77)
	c := e.client()
	fields := SignWidget(testToken, map[string]string{"id": "77", "first_name": "Root", "auth_date": fmt.Sprint(time.Now().Unix())})
	body := map[string]any{"id": 77, "first_name": "Root", "auth_date": json.Number(fields["auth_date"]), "hash": fields["hash"]}
	code, out := do(t, c, "POST", e.srv.URL+"/api/v1/auth/telegram-login", body, nil)
	if code != 200 || out["user"].(map[string]any)["role"] != "admin" {
		t.Fatalf("widget login %d %v", code, out)
	}
	if code, _ := do(t, c, "GET", e.srv.URL+"/admin", nil, nil); code != 200 {
		t.Fatalf("admin route for admin: %d", code)
	}
	body["hash"] = strings.Repeat("0", 64)
	if code, b := do(t, e.client(), "POST", e.srv.URL+"/api/v1/auth/telegram-login", body, nil); code != 401 || errCode(b) != CodeBadSignature {
		t.Fatalf("tampered widget: %d %v", code, b)
	}
	// Redirect mode (data-auth-url): signed fields in the query → cookies + 303 to "/".
	noFollow := e.client()
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	qs := neturl.Values{}
	for k, v := range fields {
		qs.Set(k, v)
	}
	res, err := noFollow.Get(e.srv.URL + "/api/v1/auth/telegram-login/callback?" + qs.Encode())
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 303 || res.Header.Get("Location") != "/" {
		t.Fatalf("callback %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if code, _ := do(t, noFollow, "GET", e.srv.URL+"/api/v1/me", nil, nil); code != 200 {
		t.Fatalf("session after callback: %d", code)
	}
	qs.Set("first_name", "Mallory") // tampered
	res, _ = noFollow.Get(e.srv.URL + "/api/v1/auth/telegram-login/callback?" + qs.Encode())
	res.Body.Close()
	if res.StatusCode != 303 || res.Header.Get("Location") != "/login?error="+CodeBadSignature {
		t.Fatalf("tampered callback %d %s", res.StatusCode, res.Header.Get("Location"))
	}

	// A regular user is not an admin.
	c2 := e.client()
	do(t, c2, "POST", e.srv.URL+"/api/v1/auth/telegram-webapp", map[string]string{"init_data": initData(78, "U")}, nil)
	if code, b := do(t, c2, "GET", e.srv.URL+"/admin", nil, nil); code != 403 || errCode(b) != CodeForbidden {
		t.Fatalf("admin route for user: %d %v", code, b)
	}
}

func TestCookieFlags(t *testing.T) {
	s := &Service{SecureCookies: true}
	rec := httptest.NewRecorder()
	s.setCookie(rec, SessionCookie, "v", true, 60)
	h := rec.Header().Get("Set-Cookie")
	for _, want := range []string{"jarvis_session=v", "HttpOnly", "Secure", "SameSite=Lax", "Path=/"} {
		if !strings.Contains(h, want) {
			t.Fatalf("Set-Cookie %q lacks %s", h, want)
		}
	}
}

func TestQuotaExceeded(t *testing.T) {
	d := storetest.New(t)
	ctx := context.Background()
	users, watches, settings := store.NewUsers(d.Pool), store.NewWatches(d.Pool), store.NewSettings(d.Pool)
	q := NewQuotas(watches, settings)
	u, _ := users.Ensure(ctx, 1)
	if q.MaxActiveWatches(ctx, "free") != 5 {
		t.Fatalf("seeded free limit %d", q.MaxActiveWatches(ctx, "free"))
	}
	_ = settings.Set(ctx, "quota.free.max_active_watches", 2)
	for i := 0; i < 2; i++ {
		if err := q.CheckNewWatch(ctx, u.ID, "free"); err != nil {
			t.Fatalf("watch %d: %v", i, err)
		}
		_, _ = watches.Create(ctx, store.NewWatch{UserID: u.ID, Provider: "gr", Params: json.RawMessage(fmt.Sprintf(`{"n":%d}`, i)), TargetKey: "k"})
	}
	err := q.CheckNewWatch(ctx, u.ID, "free")
	qe, ok := AsQuota(err)
	if !ok || qe.Limit != 2 || !strings.Contains(err.Error(), "quota_exceeded") || !strings.Contains(err.Error(), "2 active watches") {
		t.Fatalf("want quota error with limit 2, got %v", err)
	}
	if !errors.As(err, &qe) {
		t.Fatal("errors.As")
	}
	// Cancelled watches don't count.
	ws, _ := watches.ListActiveByUser(ctx, u.ID, "gr")
	_, _ = watches.Cancel(ctx, u.ID, ws[0].ID)
	if err := q.CheckNewWatch(ctx, u.ID, "free"); err != nil {
		t.Fatalf("after cancel: %v", err)
	}
}
