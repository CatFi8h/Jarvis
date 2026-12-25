package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"jarvis-bot/internal/store"
)

// ── stats ───────────────────────────────────────────────────────────────────

type providerStateJSON struct {
	Name      string     `json:"name"`
	Breaker   string     `json:"breaker"`
	OpenUntil *time.Time `json:"open_until"`
	Polls     int        `json:"polls"`
	Failures  int        `json:"failures"`
	LastPoll  *time.Time `json:"last_poll"`
}

func (s *Server) adminStats(w http.ResponseWriter, r *http.Request) {
	st, err := s.d.Reads.AdminStats(r.Context(), s.d.Now())
	if err != nil {
		internal(w, r, "stats", err)
		return
	}
	active := map[string]int{}
	for _, p := range st.ActiveByProv {
		active[p.Provider] = int(p.N)
	}
	alerts := make([]map[string]any, 0, len(st.AlertsPerDay))
	for _, a := range st.AlertsPerDay {
		alerts = append(alerts, map[string]any{"day": a.Day.UTC().Format("2006-01-02"), "count": a.N})
	}
	polls := make([]map[string]any, 0, len(st.PollsPerHour))
	for _, p := range st.PollsPerHour {
		rate := 0.0
		if p.Total > 0 {
			rate = float64(p.Ok) / float64(p.Total)
		}
		polls = append(polls, map[string]any{"hour": p.Hour, "provider": p.Provider, "total": p.Total, "ok": p.Ok,
			"success_rate": rate, "p50_ms": p.P50Ms, "p95_ms": p.P95Ms})
	}
	providers := []providerStateJSON{}
	if s.d.Check != nil {
		for _, ps := range s.d.Check.States() {
			v := providerStateJSON{Name: ps.Name, Breaker: ps.Breaker, Polls: ps.Polls, Failures: ps.Failures}
			if !ps.OpenUntil.IsZero() {
				t := ps.OpenUntil
				v.OpenUntil = &t
			}
			if !ps.LastPoll.IsZero() {
				t := ps.LastPoll
				v.LastPoll = &t
			}
			providers = append(providers, v)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"users":          map[string]any{"total": st.Users.Total, "new_7d": st.Users.New7d, "dau": st.Users.Dau},
		"active_watches": active, "alerts_per_day": alerts, "polls_per_hour": polls, "providers": providers,
	})
}

// ── users ───────────────────────────────────────────────────────────────────

type adminUserJSON struct {
	ID            int64      `json:"id"`
	TelegramID    int64      `json:"telegram_id"`
	Username      *string    `json:"username"`
	FirstName     *string    `json:"first_name"`
	Lang          string     `json:"lang"`
	Role          string     `json:"role"`
	Plan          string     `json:"plan"`
	BannedAt      *time.Time `json:"banned_at"`
	BlockedBotAt  *time.Time `json:"blocked_bot_at"`
	CreatedAt     time.Time  `json:"created_at"`
	LastSeenAt    *time.Time `json:"last_seen_at"`
	ActiveWatches int        `json:"active_watches"`
}

func adminUser(u store.User, active int) adminUserJSON {
	return adminUserJSON{ID: u.ID, TelegramID: u.TelegramID, Username: u.Username, FirstName: u.FirstName,
		Lang: u.Lang, Role: u.Role, Plan: u.Plan, BannedAt: u.BannedAt, BlockedBotAt: u.BlockedBotAt,
		CreatedAt: u.CreatedAt, LastSeenAt: u.LastSeenAt, ActiveWatches: active}
}

func (s *Server) adminListUsers(w http.ResponseWriter, r *http.Request) {
	limit, before, ok := page(w, r)
	if !ok {
		return
	}
	rows, err := s.d.Reads.AdminUsers(r.Context(), r.URL.Query().Get("q"), before, limit+1)
	if err != nil {
		internal(w, r, "admin users", err)
		return
	}
	items := make([]adminUserJSON, 0, len(rows))
	for _, x := range rows {
		items = append(items, adminUserJSON{ID: x.ID, TelegramID: x.TelegramID, Username: x.Username, FirstName: x.FirstName,
			Lang: x.Lang, Role: x.Role, Plan: x.Plan, BannedAt: x.BannedAt, BlockedBotAt: x.BlockedBotAt,
			CreatedAt: x.CreatedAt, LastSeenAt: x.LastSeenAt, ActiveWatches: int(x.ActiveWatches)})
	}
	writeJSON(w, http.StatusOK, paginate(items, limit, func(u adminUserJSON) int64 { return u.ID }))
}

var plans = map[string]bool{"free": true}

func (s *Server) adminPatchUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Role   *string `json:"role"`
		Plan   *string `json:"plan"`
		Banned *bool   `json:"banned"`
		Reason string  `json:"reason"`
	}
	if !decode(w, r, &body) {
		return
	}
	ctx, me := r.Context(), principal(r)
	u, err := s.d.Users.ByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		notFound(w, "user")
		return
	} else if err != nil {
		internal(w, r, "get user", err)
		return
	}
	switch {
	case body.Role != nil && *body.Role != store.RoleUser && *body.Role != store.RoleAdmin:
		badRequest(w, "role must be user or admin")
		return
	case body.Plan != nil && !plans[*body.Plan]:
		badRequest(w, "unknown plan %q", *body.Plan)
		return
	case id == me.UserID && ((body.Role != nil && *body.Role != store.RoleAdmin) || (body.Banned != nil && *body.Banned)):
		badRequest(w, "you can't demote or ban yourself")
		return
	}
	actor := me.UserID
	entity := fmt.Sprintf("user:%d", id)
	if body.Role != nil && *body.Role != u.Role {
		if err := s.d.Reads.SetRole(ctx, id, *body.Role); err != nil {
			internal(w, r, "set role", err)
			return
		}
		_ = s.d.Audit.Log(ctx, &actor, "user.role", entity, map[string]any{"from": u.Role, "to": *body.Role})
	}
	if body.Plan != nil && *body.Plan != u.Plan {
		if err := s.d.Reads.SetPlan(ctx, id, *body.Plan); err != nil {
			internal(w, r, "set plan", err)
			return
		}
		_ = s.d.Audit.Log(ctx, &actor, "user.plan", entity, map[string]any{"from": u.Plan, "to": *body.Plan})
	}
	if body.Banned != nil && *body.Banned != (u.BannedAt != nil) {
		if *body.Banned {
			err = s.d.Users.Ban(ctx, &actor, id, body.Reason)
		} else {
			err = s.d.Users.Unban(ctx, &actor, id)
		}
		if err != nil {
			internal(w, r, "ban", err)
			return
		}
	}
	u, err = s.d.Users.ByID(ctx, id)
	if err != nil {
		internal(w, r, "reload user", err)
		return
	}
	n, _ := s.d.Watches.CountAllActive(ctx, id)
	writeJSON(w, http.StatusOK, adminUser(u, n))
}

// ── watches, poll runs ──────────────────────────────────────────────────────

func optStr(r *http.Request, k string) *string {
	if v := r.URL.Query().Get(k); v != "" {
		return &v
	}
	return nil
}

func (s *Server) adminListWatches(w http.ResponseWriter, r *http.Request) {
	limit, before, ok := page(w, r)
	if !ok {
		return
	}
	status := optStr(r, "status")
	if status != nil && len(watchStatuses[*status]) != 1 {
		badRequest(w, "status must be active, paused, expired or cancelled")
		return
	}
	var userID *int64
	if v := r.URL.Query().Get("user_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			badRequest(w, "bad user_id")
			return
		}
		userID = &id
	}
	rows, err := s.d.Reads.AdminWatches(r.Context(), status, optStr(r, "provider"), userID, before, limit+1)
	if err != nil {
		internal(w, r, "admin watches", err)
		return
	}
	views := make([]watchJSON, 0, len(rows))
	for _, x := range rows {
		views = append(views, s.watchView(principal(r).Lang, x, true))
	}
	writeJSON(w, http.StatusOK, paginate(views, limit, func(v watchJSON) int64 { return v.ID }))
}

type pollRunJSON struct {
	ID         int64     `json:"id"`
	Provider   string    `json:"provider"`
	TargetKey  string    `json:"target_key"`
	StartedAt  time.Time `json:"started_at"`
	DurationMs int32     `json:"duration_ms"`
	HTTPStatus *int32    `json:"http_status"`
	OK         bool      `json:"ok"`
	Error      *string   `json:"error"`
}

func (s *Server) adminListPollRuns(w http.ResponseWriter, r *http.Request) {
	limit, before, ok := page(w, r)
	if !ok {
		return
	}
	var okFilter *bool
	if v := r.URL.Query().Get("ok"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			badRequest(w, "ok must be true or false")
			return
		}
		okFilter = &b
	}
	rows, err := s.d.Reads.AdminPollRuns(r.Context(), optStr(r, "provider"), okFilter, before, limit+1)
	if err != nil {
		internal(w, r, "poll runs", err)
		return
	}
	items := make([]pollRunJSON, 0, len(rows))
	for _, p := range rows {
		items = append(items, pollRunJSON{ID: p.ID, Provider: p.Provider, TargetKey: p.TargetKey, StartedAt: p.StartedAt,
			DurationMs: p.DurationMs, HTTPStatus: p.HttpStatus, OK: p.Ok, Error: p.Error})
	}
	writeJSON(w, http.StatusOK, paginate(items, limit, func(p pollRunJSON) int64 { return p.ID }))
}

// ── settings ────────────────────────────────────────────────────────────────

// settingRules: only these keys may be changed, each with a validator.
var settingRules = []struct {
	re    *regexp.Regexp
	check func(raw json.RawMessage) error
}{
	{regexp.MustCompile(`^(gr|nike)\.check_interval$`), durationAtLeast(time.Minute)},
	{regexp.MustCompile(`^alert_repeat$`), durationAtLeast(time.Minute)},
	{regexp.MustCompile(`^heartbeat_every$`), durationZeroOrAtLeast(10 * time.Minute)},
	{regexp.MustCompile(`^quota\.[a-z]+\.min_check_interval$`), durationAtLeast(time.Minute)},
	{regexp.MustCompile(`^(gr|nike)\.max_rps$`), numberIn(0.01, 5)},
	{regexp.MustCompile(`^quota\.[a-z]+\.max_active_watches$`), intIn(1, 1000)},
	{regexp.MustCompile(`^retention\.(poll_runs|seat_snapshots|notifications)_days$`), intIn(1, 3650)},
}

func parseDur(raw json.RawMessage) (time.Duration, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return 0, errors.New(`must be a duration string like "90s" or "10m"`)
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, errors.New(`must be a duration string like "90s" or "10m"`)
	}
	return d, nil
}

func durationAtLeast(min time.Duration) func(json.RawMessage) error {
	return func(raw json.RawMessage) error {
		d, err := parseDur(raw)
		if err == nil && d < min {
			err = fmt.Errorf("must be at least %s", min)
		}
		return err
	}
}

func durationZeroOrAtLeast(min time.Duration) func(json.RawMessage) error {
	return func(raw json.RawMessage) error {
		d, err := parseDur(raw)
		if err == nil && d != 0 && d < min {
			err = fmt.Errorf(`must be "0s" (off) or at least %s`, min)
		}
		return err
	}
}

func numberIn(min, max float64) func(json.RawMessage) error {
	return func(raw json.RawMessage) error {
		var f float64
		if err := json.Unmarshal(raw, &f); err != nil || f < min || f > max {
			return fmt.Errorf("must be a number between %g and %g", min, max)
		}
		return nil
	}
}

func intIn(min, max int) func(json.RawMessage) error {
	return func(raw json.RawMessage) error {
		var n int
		if err := json.Unmarshal(raw, &n); err != nil || n < min || n > max {
			return fmt.Errorf("must be an integer between %d and %d", min, max)
		}
		return nil
	}
}

// validateSetting returns nil if key may be set to raw.
func validateSetting(key string, raw json.RawMessage) error {
	for _, rule := range settingRules {
		if rule.re.MatchString(key) {
			return rule.check(raw)
		}
	}
	return errors.New("unknown or read-only setting")
}

type settingJSON struct {
	Key       string          `json:"key"`
	Value     json.RawMessage `json:"value"`
	UpdatedAt time.Time       `json:"updated_at"`
}

func (s *Server) writeSettings(w http.ResponseWriter, r *http.Request) {
	rows, err := s.d.Reads.Settings(r.Context())
	if err != nil {
		internal(w, r, "settings", err)
		return
	}
	items := make([]settingJSON, 0, len(rows))
	for _, x := range rows {
		items = append(items, settingJSON{Key: x.Key, Value: x.Value, UpdatedAt: x.UpdatedAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) adminGetSettings(w http.ResponseWriter, r *http.Request) { s.writeSettings(w, r) }

func (s *Server) adminPutSettings(w http.ResponseWriter, r *http.Request) {
	var body map[string]json.RawMessage
	if !decode(w, r, &body) {
		return
	}
	if len(body) == 0 {
		badRequest(w, "send at least one key")
		return
	}
	for k, v := range body { // validate everything before changing anything
		if err := validateSetting(k, v); err != nil {
			badRequest(w, "%s: %v", k, err)
			return
		}
	}
	ctx, actor := r.Context(), principal(r).UserID
	for k, v := range body {
		old, _ := s.d.Settings.Raw(ctx, k)
		if err := s.d.Settings.Set(ctx, k, v); err != nil {
			internal(w, r, "set setting", err)
			return
		}
		_ = s.d.Audit.Log(ctx, &actor, "settings.update", "setting:"+k, map[string]any{"from": old, "to": v})
	}
	s.writeSettings(w, r)
}

// ── audit ───────────────────────────────────────────────────────────────────

type auditJSON struct {
	ID          int64           `json:"id"`
	ActorUserID *int64          `json:"actor_user_id"`
	Action      string          `json:"action"`
	Entity      string          `json:"entity"`
	Data        json.RawMessage `json:"data"`
	At          time.Time       `json:"at"`
}

func (s *Server) adminAudit(w http.ResponseWriter, r *http.Request) {
	limit, before, ok := page(w, r)
	if !ok {
		return
	}
	rows, err := s.d.Reads.AuditPage(r.Context(), before, limit+1)
	if err != nil {
		internal(w, r, "audit", err)
		return
	}
	items := make([]auditJSON, 0, len(rows))
	for _, a := range rows {
		items = append(items, auditJSON{ID: a.ID, ActorUserID: a.ActorUserID, Action: a.Action, Entity: a.Entity, Data: a.Data, At: a.At})
	}
	writeJSON(w, http.StatusOK, paginate(items, limit, func(a auditJSON) int64 { return a.ID }))
}
