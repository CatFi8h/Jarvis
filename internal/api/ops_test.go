package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpsEndpoints(t *testing.T) {
	ok := true
	srv := httptest.NewServer(NewOps(":0", func(context.Context) ReadyState {
		return ReadyState{OK: ok, DB: "ok", Migrations: map[bool]string{true: "ok", false: "pending"}[ok], Version: "1.2.3"}
	}).Handler())
	defer srv.Close()

	res, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || string(body) != "ok\n" || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("healthz %d %q %v", res.StatusCode, body, res.Header)
	}
	for _, want := range []int{200, 503} {
		ok = want == 200
		res, err := http.Get(srv.URL + "/readyz")
		if err != nil {
			t.Fatal(err)
		}
		var st ReadyState
		_ = json.NewDecoder(res.Body).Decode(&st)
		res.Body.Close()
		if res.StatusCode != want || st.Version != "1.2.3" || st.OK != ok {
			t.Fatalf("readyz = %d %+v, want %d", res.StatusCode, st, want)
		}
	}
	// Ops-only server: nothing else.
	if res, _ := http.Get(srv.URL + "/api/v1/me"); res.StatusCode != 404 {
		t.Fatalf("ops server served /api/v1/me: %d", res.StatusCode)
	}
}

// The SPA's CSP must let Telegram's Login Widget and web clients work, while
// API responses stay unframeable.
func TestSecurityHeaders(t *testing.T) {
	h := securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	get := func(path string) http.Header {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		return rec.Header()
	}
	app := get("/watches")
	csp := app.Get("Content-Security-Policy")
	for _, want := range []string{
		"script-src 'self' https://telegram.org", "frame-src https://oauth.telegram.org",
		"frame-ancestors 'self' https://web.telegram.org", "default-src 'self'", "object-src 'none'",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("app CSP lacks %q: %s", want, csp)
		}
	}
	if app.Get("X-Frame-Options") != "" || app.Get("Strict-Transport-Security") == "" || app.Get("Referrer-Policy") == "" {
		t.Errorf("app headers %v", app)
	}
	api := get("/api/v1/me")
	if api.Get("X-Frame-Options") != "DENY" || !strings.Contains(api.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Errorf("api headers %v", api)
	}
	if get("/readyz").Get("Cache-Control") != "no-store" {
		t.Error("readyz cacheable")
	}
}
