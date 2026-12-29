// Package api is the REST API v1 (/api/v1) described by api/openapi.yaml —
// the contract the SPA uses — plus the SPA itself (internal/webui) at every
// other path. Auth comes from internal/auth (tma header or session
// cookie); every handler reads the caller from the request context and scopes
// its queries to them.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"jarvis-bot/internal/auth"
	"jarvis-bot/internal/gr"
	platformlog "jarvis-bot/internal/platform/log"
	"jarvis-bot/internal/store"
	"jarvis-bot/internal/watch"
)

// GR is the gr feature the API uses (gr.App).
type GR interface {
	Directions() []gr.Direction
	DateRange() (min, max string)
	TrainsFor(chatID, dir, date string) (route string, trains []gr.TrainInfo, err error)
	CreateSearch(chatID, dir, date, trainNum, depTime string) (gr.SearchView, error)
	BookURL(lang, from, to, date string) string
}

// Subscriber opts a chat in to a provider (nike.App).
type Subscriber interface {
	Subscribe(chatID string) error
}

// Checker polls watches now (watch.Scheduler.CheckNow).
type Checker interface {
	CheckNow(ctx context.Context, ids ...int64) (map[int64]watch.CheckResult, error)
	States() []watch.ProviderState
}

// Deps are the API's collaborators.
type Deps struct {
	Auth      *auth.Service
	GR        GR         // nil when gr is disabled
	Nike      Subscriber // nil when nike commands are off
	Check     Checker
	Users     *store.Users
	Watches   *store.Watches
	Reads     *store.Reads
	Settings  *store.Settings
	Audit     *store.Audit
	Quotas    *auth.Quotas
	Providers []string      // enabled providers
	AppURL    func() string // Mini App URL ("" if unknown)
	BotName   func() string // bot @username without @ ("" until known): Login Widget, t.me links
	Web       http.Handler  // the SPA, served for every non-/api path (nil = none)
	Ready     ReadyFunc     // /readyz (nil = no ops endpoints)
	Now       func() time.Time
}

// Server serves the API and the Mini App.
type Server struct {
	addr   string
	d      Deps
	limits *limiter
}

// New returns the server listening on addr.
func New(addr string, d Deps) *Server {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.AppURL == nil {
		d.AppURL = func() string { return "" }
	}
	if d.BotName == nil {
		d.BotName = func() string { return "" }
	}
	return &Server{addr: addr, d: d, limits: newLimiter()}
}

// Handler is the full route table with middleware.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	if s.d.Web != nil {
		mux.Handle("/", s.d.Web)
	}
	s.d.Auth.LoginRoutes(mux) // /api/v1/auth/*

	user := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.authed(h, false)) }
	admin := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.authed(h, true)) }

	user("GET /api/v1/me", s.getMe)
	user("PATCH /api/v1/me", s.patchMe)
	// Public: the signed-out landing page needs the bot name; nothing here is private.
	mux.Handle("GET /api/v1/meta", http.HandlerFunc(s.getMeta))
	if s.d.Ready != nil {
		opsRoutes(mux, s.d.Ready)
	}
	user("GET /api/v1/trains", s.listTrains)
	user("GET /api/v1/watches", s.listWatches)
	user("POST /api/v1/watches", s.createWatch)
	user("GET /api/v1/watches/{id}", s.getWatch)
	user("PATCH /api/v1/watches/{id}", s.patchWatch)
	user("DELETE /api/v1/watches/{id}", s.deleteWatch)
	mux.Handle("POST /api/v1/watches/{id}/check", s.authedWith(s.checkWatch, false, s.limits.check))
	user("GET /api/v1/watches/{id}/history", s.watchHistory)
	user("GET /api/v1/availability", s.availability)
	user("GET /api/v1/notifications", s.listNotifications)

	admin("GET /api/v1/admin/stats", s.adminStats)
	admin("GET /api/v1/admin/users", s.adminListUsers)
	admin("PATCH /api/v1/admin/users/{id}", s.adminPatchUser)
	admin("GET /api/v1/admin/watches", s.adminListWatches)
	admin("GET /api/v1/admin/poll-runs", s.adminListPollRuns)
	admin("GET /api/v1/admin/settings", s.adminGetSettings)
	admin("PUT /api/v1/admin/settings", s.adminPutSettings)
	admin("GET /api/v1/admin/audit", s.adminAudit)
	admin("GET /api/v1/admin/users/{id}/notifications", s.adminUserNotifications)
	admin("POST /api/v1/admin/watches/cancel", s.adminCancelWatches)
	admin("GET /api/v1/admin/poll-errors", s.adminPollErrors)
	admin("POST /api/v1/admin/broadcast", s.adminBroadcast)
	mux.Handle("/api/", s.d.Auth.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "not_found", "no such endpoint")
	})))
	return requestID(recoverer(accessLog(securityHeaders(bodyLimit(mux)))))
}

// authed wraps h with authentication, the role check and the per-user rate
// limit.
func (s *Server) authed(h http.HandlerFunc, admin bool) http.Handler {
	return s.authedWith(h, admin, s.limits.general)
}

func (s *Server) authedWith(h http.HandlerFunc, admin bool, bucket func(userID int64) bool) http.Handler {
	inner := http.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.FromContext(r.Context())
		noteUser(r.Context(), p.UserID)
		if !bucket(p.UserID) {
			w.Header().Set("Retry-After", "5")
			writeErr(w, http.StatusTooManyRequests, "rate_limited", "too many requests — slow down")
			return
		}
		h(w, r)
	}))
	if admin {
		inner = auth.RequireAdmin(inner)
	} else {
		inner = auth.RequireUser(inner)
	}
	return s.d.Auth.Middleware(inner)
}

// Run serves until ctx is cancelled.
func (s *Server) Run(ctx context.Context) {
	serve(ctx, s.addr, s.Handler(), platformlog.For("api"))
}

// serve runs an HTTP server until ctx ends, then drains in-flight requests
// for up to 5 s (graceful shutdown).
func serve(ctx context.Context, addr string, h http.Handler, log *slog.Logger) {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: 120 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	log.Info("listening", "addr", addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("server error", "err", err)
	}
}
