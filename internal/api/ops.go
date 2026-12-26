package api

// Ops endpoints for load balancers, uptime monitors and deploy checks. They
// sit outside /api/v1 and need no auth:
//
//	GET /healthz  200 "ok" while the process serves HTTP (liveness)
//	GET /readyz   200 when the database answers and every migration is
//	              applied, else 503; the body says which part failed, whether
//	              this instance is the leader, and the version (readiness)

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	platformlog "jarvis-bot/internal/platform/log"
)

// ReadyState is the /readyz body.
type ReadyState struct {
	OK         bool      `json:"ok"`
	DB         string    `json:"db"`         // "ok" | "error"
	Migrations string    `json:"migrations"` // "ok" | "pending" | "error"
	Leader     bool      `json:"leader"`     // runs the Telegram listener, scheduler and sender
	Version    string    `json:"version"`
	Commit     string    `json:"commit,omitempty"`
	StartedAt  time.Time `json:"started_at"`
	UptimeSec  int64     `json:"uptime_s"`
}

// ReadyFunc reports readiness; it should answer within a few seconds.
type ReadyFunc func(ctx context.Context) ReadyState

func opsRoutes(mux *http.ServeMux, ready ReadyFunc) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		st := ready(ctx)
		code := http.StatusOK
		if !st.OK {
			code = http.StatusServiceUnavailable
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(st)
	})
}

// OpsServer serves only /healthz and /readyz — used when the Mini App (and
// so the full API) is off, so monitors and deploy checks still work.
type OpsServer struct {
	addr  string
	ready ReadyFunc
}

// NewOps returns an OpsServer listening on addr.
func NewOps(addr string, ready ReadyFunc) *OpsServer { return &OpsServer{addr: addr, ready: ready} }

// Handler is the ops-only handler.
func (o *OpsServer) Handler() http.Handler {
	mux := http.NewServeMux()
	opsRoutes(mux, o.ready)
	return securityHeaders(mux)
}

// Run serves until ctx is cancelled.
func (o *OpsServer) Run(ctx context.Context) {
	serve(ctx, o.addr, o.Handler(), platformlog.For("ops"))
}
