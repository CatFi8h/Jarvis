package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	platformlog "jarvis-bot/internal/platform/log"
)

// ── request id + access log ─────────────────────────────────────────────────

type logInfoKey struct{}

// logInfo is filled in by inner layers (the authenticated user) and read by
// the access log after the handler returns.
type logInfo struct {
	requestID string
	userID    int64
}

func noteUser(ctx context.Context, id int64) {
	if li, ok := ctx.Value(logInfoKey{}).(*logInfo); ok {
		li.userID = id
	}
}

// requestID takes a sane incoming X-Request-ID or makes one, and echoes it.
func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if len(id) == 0 || len(id) > 64 || strings.ContainsAny(id, " \t\r\n") {
			b := make([]byte, 8)
			_, _ = rand.Read(b)
			id = hex.EncodeToString(b)
		}
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), logInfoKey{}, &logInfo{requestID: id})))
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

// accessLog logs one line per API request: no headers (auth lives there), no
// query string (it can carry ids/dates but nothing secret; kept out for
// brevity), no bodies.
func accessLog(next http.Handler) http.Handler {
	log := platformlog.For("http")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		li, _ := r.Context().Value(logInfoKey{}).(*logInfo)
		attrs := []any{"method", r.Method, "path", r.URL.Path, "status", sw.status,
			"bytes", sw.bytes, "duration_ms", time.Since(start).Milliseconds()}
		if li != nil {
			attrs = append(attrs, "request_id", li.requestID)
			if li.userID != 0 {
				attrs = append(attrs, "user_id", li.userID)
			}
		}
		log.Info("request", attrs...)
	})
}

// recoverer turns a handler panic into a 500 instead of killing the server.
func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				li, _ := r.Context().Value(logInfoKey{}).(*logInfo)
				rid := ""
				if li != nil {
					rid = li.requestID
				}
				platformlog.For("http").Error("handler panic", "path", r.URL.Path, "request_id", rid,
					"panic", v, "stack", string(debug.Stack()))
				writeErr(w, http.StatusInternalServerError, "internal", "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// appCSP is the policy for the SPA pages. They load only their own bundle,
// plus Telegram's Login Widget (telegram.org script → oauth.telegram.org
// iframe). Inline style attributes are allowed: React and ECharts set them.
// frame-ancestors lets Telegram's web clients embed the Mini App (the mobile
// and desktop apps use a webview, not a frame).
const appCSP = "default-src 'self'; " +
	"script-src 'self' https://telegram.org; " +
	"frame-src https://oauth.telegram.org https://telegram.org; " +
	"style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: https://telegram.org https://t.me https://*.telegram.org; " +
	"font-src 'self' data:; connect-src 'self'; " +
	"base-uri 'self'; form-action 'self'; object-src 'none'; " +
	"frame-ancestors 'self' https://web.telegram.org https://*.telegram.org"

// securityHeaders sets headers on every response. JSON API responses can't be
// sniffed, framed or cached; the SPA gets appCSP. HSTS is ignored by browsers
// over plain HTTP, so it's safe to always send (TLS ends at Caddy/cloudflared).
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Strict-Transport-Security", "max-age=31536000")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			h.Set("Cache-Control", "no-store")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		} else {
			h.Set("Content-Security-Policy", appCSP)
		}
		next.ServeHTTP(w, r)
	})
}

// maxBody caps JSON request bodies.
const maxBody = 64 << 10

func bodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		}
		next.ServeHTTP(w, r)
	})
}

// ── per-user rate limits ────────────────────────────────────────────────────

// bucket is a token bucket (rate per second, burst capacity).
type bucket struct {
	tokens float64
	last   time.Time
}

type limiter struct {
	mu      sync.Mutex
	now     func() time.Time
	buckets map[string]*bucket
}

func newLimiter() *limiter {
	return &limiter{now: time.Now, buckets: map[string]*bucket{}}
}

func (l *limiter) allow(key string, rate, burst float64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) > 100_000 { // crude bound; a restart clears it anyway
			l.buckets = map[string]*bucket{}
		}
		b = &bucket{tokens: burst, last: now}
		l.buckets[key] = b
	}
	b.tokens += now.Sub(b.last).Seconds() * rate
	if b.tokens > burst {
		b.tokens = burst
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// general: 20 req/s, burst 40 per user.
func (l *limiter) general(userID int64) bool {
	return l.allow("g:"+itoa(userID), 20, 40)
}

// check: the on-demand poll endpoint, 1 per 5 s per user.
func (l *limiter) check(userID int64) bool {
	return l.allow("c:"+itoa(userID), 0.2, 1)
}
