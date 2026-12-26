package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	platformlog "jarvis-bot/internal/platform/log"
	"jarvis-bot/internal/store"
)

// Cookie and header names.
const (
	SessionCookie = "jarvis_session"
	CSRFCookie    = "jarvis_csrf"
	CSRFHeader    = "X-CSRF-Token"
)

// Session lifetime: 30 days, sliding. The expiry is pushed forward at most
// once per extendEvery so a busy client doesn't write on every request.
const (
	SessionTTL  = 30 * 24 * time.Hour
	extendEvery = time.Hour
)

// Principal is the authenticated caller, put in the request context.
type Principal struct {
	UserID     int64  `json:"id"`
	TelegramID int64  `json:"telegram_id"`
	Username   string `json:"username,omitempty"`
	FirstName  string `json:"first_name,omitempty"`
	Role       string `json:"role"`
	Plan       string `json:"plan"`
	Lang       string `json:"lang"`
	ViaSession bool   `json:"-"` // cookie (CSRF applies) vs tma header
}

// IsAdmin reports the admin role.
func (p Principal) IsAdmin() bool { return p.Role == store.RoleAdmin }

// ChatID is the Telegram id as the string the bot features use.
func (p Principal) ChatID() string { return strconv.FormatInt(p.TelegramID, 10) }

type ctxKey struct{}

// FromContext returns the request's principal, if authenticated.
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

// WithPrincipal returns ctx carrying p (tests, internal calls).
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

func principalOf(u store.User, viaSession bool) Principal {
	p := Principal{UserID: u.ID, TelegramID: u.TelegramID, Role: u.Role, Plan: u.Plan, Lang: u.Lang, ViaSession: viaSession}
	if u.Username != nil {
		p.Username = *u.Username
	}
	if u.FirstName != nil {
		p.FirstName = *u.FirstName
	}
	return p
}

// Users is what auth needs from the users repository.
type Users interface {
	UpsertFromTelegram(ctx context.Context, tgID int64, username, firstName, lang string) (store.User, error)
}

// Sessions is what auth needs from the sessions repository.
type Sessions interface {
	Create(ctx context.Context, tokenHash []byte, userID int64, expires time.Time, userAgent string) error
	Lookup(ctx context.Context, tokenHash []byte) (store.User, time.Time, error)
	Extend(ctx context.Context, tokenHash []byte, expires time.Time) error
	Delete(ctx context.Context, tokenHash []byte) error
}

// Auditor records security events.
type Auditor interface {
	Log(ctx context.Context, actor *int64, action, entity string, data any) error
}

// Service authenticates requests and manages sessions.
type Service struct {
	botToken string
	users    Users
	sessions Sessions
	audit    Auditor
	now      func() time.Time
	// SecureCookies sets the Secure flag (default true; browsers accept it on
	// http://localhost too).
	SecureCookies bool
}

// NewService returns the auth service.
func NewService(botToken string, users Users, sessions Sessions, audit Auditor) *Service {
	return &Service{botToken: botToken, users: users, sessions: sessions, audit: audit, now: time.Now, SecureCookies: true}
}

// API error codes.
const (
	CodeUnauthorized   = "unauthorized"
	CodeBadSignature   = "bad_signature"
	CodeSessionExpired = "session_expired"
	CodeBanned         = "account_banned"
	CodeCSRF           = "csrf_failed"
	CodeForbidden      = "forbidden"
	CodeBadRequest     = "bad_request"
	CodeInternal       = "internal"
)

// WriteError writes the API error shape {"error":{"code","message"}}.
func WriteError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func randomToken() (string, []byte, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	tok := base64.RawURLEncoding.EncodeToString(b)
	return tok, HashToken(tok), nil
}

// HashToken is what the sessions table stores for a cookie token.
func HashToken(tok string) []byte {
	h := sha256.Sum256([]byte(tok))
	return h[:]
}

func (s *Service) setCookie(w http.ResponseWriter, name, value string, httpOnly bool, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: httpOnly, Secure: s.SecureCookies, SameSite: http.SameSiteLaxMode,
	})
}

func (s *Service) clearCookies(w http.ResponseWriter) {
	s.setCookie(w, SessionCookie, "", true, -1)
	s.setCookie(w, CSRFCookie, "", false, -1)
}

// ErrBanned means the account is banned.
var ErrBanned = errors.New("account banned")

// startSession upserts the Telegram user and opens a session; it sets the
// session and CSRF cookies and returns the principal and CSRF token.
func (s *Service) startSession(w http.ResponseWriter, r *http.Request, tu TelegramUser, method string) (Principal, string, error) {
	ctx := r.Context()
	u, err := s.users.UpsertFromTelegram(ctx, tu.ID, tu.Username, tu.FirstName, tu.LanguageCode)
	if err != nil {
		return Principal{}, "", err
	}
	if u.BannedAt != nil {
		return Principal{}, "", ErrBanned
	}
	tok, hash, err := randomToken()
	if err != nil {
		return Principal{}, "", err
	}
	if err := s.sessions.Create(ctx, hash, u.ID, s.now().Add(SessionTTL), truncate(r.UserAgent(), 300)); err != nil {
		return Principal{}, "", err
	}
	csrf, _, err := randomToken()
	if err != nil {
		return Principal{}, "", err
	}
	s.setCookie(w, SessionCookie, tok, true, int(SessionTTL.Seconds()))
	s.setCookie(w, CSRFCookie, csrf, false, int(SessionTTL.Seconds()))
	uid := u.ID
	_ = s.audit.Log(ctx, &uid, "auth.login", fmt.Sprintf("user:%d", u.ID), map[string]any{"method": method})
	return principalOf(u, true), csrf, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// fromTMA authenticates "Authorization: tma <initData>".
func (s *Service) fromTMA(ctx context.Context, initData string) (Principal, error) {
	tu, err := VerifyInitData(initData, s.botToken, InitDataMaxAge, s.now())
	if err != nil {
		return Principal{}, err
	}
	u, err := s.users.UpsertFromTelegram(ctx, tu.ID, tu.Username, tu.FirstName, tu.LanguageCode)
	if err != nil {
		return Principal{}, err
	}
	if u.BannedAt != nil {
		return Principal{}, ErrBanned
	}
	return principalOf(u, false), nil
}

var errSessionExpired = errors.New("session expired")

// fromCookie authenticates the session cookie, sliding its expiry.
func (s *Service) fromCookie(w http.ResponseWriter, r *http.Request, tok string) (Principal, error) {
	hash := HashToken(tok)
	u, exp, err := s.sessions.Lookup(r.Context(), hash)
	if errors.Is(err, store.ErrNotFound) {
		return Principal{}, errSessionExpired
	}
	if err != nil {
		return Principal{}, err
	}
	now := s.now()
	if !exp.After(now) {
		_ = s.sessions.Delete(r.Context(), hash)
		return Principal{}, errSessionExpired
	}
	if u.BannedAt != nil {
		return Principal{}, ErrBanned
	}
	if exp.Sub(now) < SessionTTL-extendEvery {
		if err := s.sessions.Extend(r.Context(), hash, now.Add(SessionTTL)); err == nil {
			s.setCookie(w, SessionCookie, tok, true, int(SessionTTL.Seconds()))
		}
	}
	return principalOf(u, true), nil
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// csrfOK: cookie-authenticated mutations need X-CSRF-Token == jarvis_csrf cookie.
func csrfOK(r *http.Request) bool {
	c, err := r.Cookie(CSRFCookie)
	h := r.Header.Get(CSRFHeader)
	return err == nil && c.Value != "" && h != "" && subtle.ConstantTimeCompare([]byte(c.Value), []byte(h)) == 1
}

// Middleware authenticates the request (a valid tma header, else a valid
// session cookie) and puts the Principal in the context. Requests without
// credentials pass through anonymous (RequireUser rejects them); invalid
// credentials, banned users and failed CSRF checks are rejected here.
func (s *Service) Middleware(next http.Handler) http.Handler {
	log := platformlog.For("auth")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var (
			p   Principal
			err error
		)
		if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "tma ") {
			p, err = s.fromTMA(r.Context(), strings.TrimPrefix(h, "tma "))
		} else if c, cerr := r.Cookie(SessionCookie); cerr == nil && c.Value != "" {
			p, err = s.fromCookie(w, r, c.Value)
			if err == nil && !safeMethod(r.Method) && !csrfOK(r) {
				WriteError(w, http.StatusForbidden, CodeCSRF, "missing or wrong "+CSRFHeader+" header")
				return
			}
		} else {
			next.ServeHTTP(w, r)
			return
		}
		switch {
		case err == nil:
			next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
		case errors.Is(err, ErrBanned):
			WriteError(w, http.StatusForbidden, CodeBanned, "this account is banned")
		case errors.Is(err, ErrBadSignature):
			WriteError(w, http.StatusUnauthorized, CodeBadSignature, "Telegram signature invalid or expired")
		case errors.Is(err, errSessionExpired):
			s.clearCookies(w)
			WriteError(w, http.StatusUnauthorized, CodeSessionExpired, "session expired — log in again")
		default:
			log.Error("authentication failed", "err", err)
			WriteError(w, http.StatusInternalServerError, CodeInternal, "authentication unavailable")
		}
	})
}

// RequireUser rejects anonymous requests (401).
func RequireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := FromContext(r.Context()); !ok {
			WriteError(w, http.StatusUnauthorized, CodeUnauthorized, "log in first")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireAdmin rejects non-admins (401 anonymous, 403 others).
func RequireAdmin(next http.Handler) http.Handler {
	return RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, _ := FromContext(r.Context()); !p.IsAdmin() {
			WriteError(w, http.StatusForbidden, CodeForbidden, "admins only")
			return
		}
		next.ServeHTTP(w, r)
	}))
}

// LoginRoutes registers the login/logout endpoints on mux.
func (s *Service) LoginRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/auth/telegram-webapp", s.handleWebAppLogin)
	mux.HandleFunc("POST /api/v1/auth/telegram-login", s.handleWidgetLogin)
	mux.HandleFunc("GET /api/v1/auth/telegram-login/callback", s.handleWidgetRedirect)
	mux.Handle("POST /api/v1/auth/logout", s.Middleware(RequireUser(http.HandlerFunc(s.handleLogout))))
}

// Routes is LoginRoutes plus a minimal GET /api/v1/me (the API package serves
// a richer /me).
func (s *Service) Routes(mux *http.ServeMux) {
	s.LoginRoutes(mux)
	mux.Handle("GET /api/v1/me", s.Middleware(RequireUser(http.HandlerFunc(handleMe))))
}

func (s *Service) loginResponse(w http.ResponseWriter, p Principal, csrf string, err error) {
	switch {
	case err == nil:
		writeJSON(w, map[string]any{"user": p, "csrf_token": csrf})
	case errors.Is(err, ErrBanned):
		WriteError(w, http.StatusForbidden, CodeBanned, "this account is banned")
	case errors.Is(err, ErrBadSignature):
		WriteError(w, http.StatusUnauthorized, CodeBadSignature, "Telegram signature invalid or expired")
	default:
		platformlog.For("auth").Error("login failed", "err", err)
		WriteError(w, http.StatusInternalServerError, CodeInternal, "login unavailable")
	}
}

func (s *Service) handleWebAppLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		InitData string `json:"init_data"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil || body.InitData == "" {
		WriteError(w, http.StatusBadRequest, CodeBadRequest, `body must be {"init_data": "<Telegram.WebApp.initData>"}`)
		return
	}
	tu, err := VerifyInitData(body.InitData, s.botToken, InitDataMaxAge, s.now())
	if err != nil {
		s.loginResponse(w, Principal{}, "", err)
		return
	}
	p, csrf, err := s.startSession(w, r, tu, "telegram-webapp")
	s.loginResponse(w, p, csrf, err)
}

func (s *Service) handleWidgetLogin(w http.ResponseWriter, r *http.Request) {
	var raw map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&raw); err != nil {
		WriteError(w, http.StatusBadRequest, CodeBadRequest, "body must be the Login Widget's user object")
		return
	}
	// The widget sends numbers for id/auth_date; the hash is over their text.
	fields := make(map[string]string, len(raw))
	for k, v := range raw {
		switch x := v.(type) {
		case string:
			fields[k] = x
		case float64:
			fields[k] = strconv.FormatInt(int64(x), 10)
		default:
			fields[k] = fmt.Sprint(x)
		}
	}
	tu, err := VerifyLoginWidget(fields, s.botToken, LoginWidgetMaxAge, s.now())
	if err != nil {
		s.loginResponse(w, Principal{}, "", err)
		return
	}
	p, csrf, err := s.startSession(w, r, tu, "telegram-login")
	s.loginResponse(w, p, csrf, err)
}

// handleWidgetRedirect is the Login Widget's redirect mode (data-auth-url):
// Telegram sends the browser here with the signed user fields in the query.
// The page's CSP forbids eval, which the widget's callback mode (data-onauth)
// needs, so the web login uses this. Success → session cookies + redirect to
// "/"; failure → back to /login?error=<code>.
func (s *Service) handleWidgetRedirect(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	fields := make(map[string]string, len(q))
	for k, v := range q {
		if len(v) != 1 {
			http.Redirect(w, r, "/login?error="+CodeBadSignature, http.StatusSeeOther)
			return
		}
		fields[k] = v[0]
	}
	tu, err := VerifyLoginWidget(fields, s.botToken, LoginWidgetMaxAge, s.now())
	if err == nil {
		_, _, err = s.startSession(w, r, tu, "telegram-login")
	}
	switch {
	case err == nil:
		http.Redirect(w, r, "/", http.StatusSeeOther)
	case errors.Is(err, ErrBanned):
		http.Redirect(w, r, "/login?error="+CodeBanned, http.StatusSeeOther)
	case errors.Is(err, ErrBadSignature):
		http.Redirect(w, r, "/login?error="+CodeBadSignature, http.StatusSeeOther)
	default:
		platformlog.For("auth").Error("widget redirect login", "err", err)
		http.Redirect(w, r, "/login?error=internal", http.StatusSeeOther)
	}
}

func (s *Service) handleLogout(w http.ResponseWriter, r *http.Request) {
	p, _ := FromContext(r.Context())
	if c, err := r.Cookie(SessionCookie); err == nil && c.Value != "" {
		if err := s.sessions.Delete(r.Context(), HashToken(c.Value)); err != nil {
			platformlog.For("auth").Error("logout: delete session", "err", err)
		}
	}
	s.clearCookies(w)
	uid := p.UserID
	_ = s.audit.Log(r.Context(), &uid, "auth.logout", fmt.Sprintf("user:%d", p.UserID), nil)
	writeJSON(w, map[string]any{"ok": true})
}

func handleMe(w http.ResponseWriter, r *http.Request) {
	p, _ := FromContext(r.Context())
	writeJSON(w, p)
}
