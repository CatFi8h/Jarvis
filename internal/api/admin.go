package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"jarvis-bot/internal/i18n"
	"jarvis-bot/internal/platform/buildinfo"
	grprov "jarvis-bot/internal/providers/gr"
	"jarvis-bot/internal/store"
	"jarvis-bot/internal/watch"
)

// ── stats ───────────────────────────────────────────────────────────────────

type providerStateJSON struct {
	Name      string     `json:"name"`
	Breaker   string     `json:"breaker"`
	OpenUntil *time.Time `json:"open_until"`
	Polls     int        `json:"polls"`
	Failures  int        `json:"failures"`
	LastPoll  *time.Time `json:"last_poll"`
	// From poll_runs (true on every instance; the fields above come from this
	// instance's scheduler, which only runs on the leader).
	LastOK    *time.Time `json:"last_ok"`
	Polls1h   int        `json:"polls_1h"`
	Failed1h  int        `json:"failed_1h"`
	ErrorRate float64    `json:"error_rate_1h"`
}

// kpi is a dashboard value with the value a week earlier (nil = unknown).
type kpi struct {
	Value int  `json:"value"`
	Prev  *int `json:"prev"`
}

func ptr[T any](v T) *T { return &v }

// targetLabel turns a target key into a display label and date when the
// provider's key format is known (gr: "<from>-<to>-YYYY-MM-DD").
func targetLabel(provider, key string) (label, date string) {
	if provider == "gr" {
		if parts := strings.SplitN(key, "-", 3); len(parts) == 3 {
			return grprov.RouteLabel(parts[0], parts[1]), parts[2]
		}
	}
	return key, ""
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

	// One card per enabled provider: scheduler state (leader) + poll_runs.
	byName := map[string]*providerStateJSON{}
	providers := []*providerStateJSON{}
	card := func(name string) *providerStateJSON {
		if c, ok := byName[name]; ok {
			return c
		}
		c := &providerStateJSON{Name: name, Breaker: "closed"}
		byName[name] = c
		providers = append(providers, c)
		return c
	}
	for _, name := range s.d.Providers {
		card(name)
	}
	if s.d.Check != nil {
		for _, ps := range s.d.Check.States() {
			c := card(ps.Name)
			c.Breaker, c.Polls, c.Failures = ps.Breaker, ps.Polls, ps.Failures
			if !ps.OpenUntil.IsZero() {
				c.OpenUntil = ptr(ps.OpenUntil)
			}
			if !ps.LastPoll.IsZero() {
				c.LastPoll = ptr(ps.LastPoll)
			}
		}
	}
	for _, h := range st.Health {
		c := card(h.Provider)
		if !h.LastOk.IsZero() {
			c.LastOK = ptr(h.LastOk)
		}
		c.Polls1h, c.Failed1h = int(h.Total), int(h.Failed)
		if h.Total > 0 {
			c.ErrorRate = float64(h.Failed) / float64(h.Total)
		}
	}

	top := make([]map[string]any, 0, len(st.TopTargets))
	for _, t := range st.TopTargets {
		label, date := targetLabel(t.Provider, t.TargetKey)
		top = append(top, map[string]any{"provider": t.Provider, "target_key": t.TargetKey, "label": label, "date": date, "count": t.N})
	}
	k := st.KPIs
	writeJSON(w, http.StatusOK, map[string]any{
		"users": map[string]any{"total": st.Users.Total, "new_7d": st.Users.New7d, "dau": st.Users.Dau},
		"kpis": map[string]kpi{
			"users":          {int(k.UsersTotal), ptr(int(k.UsersTotalPrev))},
			"new_7d":         {int(k.New7d), ptr(int(k.New7dPrev))},
			"dau":            {int(k.Dau), ptr(int(k.DauPrev))},
			"active_watches": {int(k.ActiveWatches), nil}, // no history of watch states
			"alerts_today":   {int(k.AlertsToday), ptr(int(k.AlertsTodayPrev))},
		},
		"active_watches": active, "alerts_per_day": alerts, "polls_per_hour": polls, "providers": providers,
		"top_targets": top,
		"app": map[string]any{"version": buildinfo.Version, "commit": buildinfo.Commit,
			"started_at": buildinfo.Started(), "uptime_s": int64(time.Since(buildinfo.Started()).Seconds())},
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

// adminUserNotifications lists a user's notifications, rendered in the
// admin's language.
func (s *Server) adminUserNotifications(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if _, err := s.d.Users.ByID(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		notFound(w, "user")
		return
	} else if err != nil {
		internal(w, r, "get user", err)
		return
	}
	s.writeNotifications(w, r, id, principal(r).Lang)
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
	date := optStr(r, "date")
	if date != nil && !dateRe.MatchString(*date) {
		badRequest(w, "date must be YYYY-MM-DD")
		return
	}
	rows, err := s.d.Reads.AdminWatches(r.Context(), status, optStr(r, "provider"), date, userID, before, limit+1)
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

var dateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// maxBulk caps one bulk cancel request.
const maxBulk = 500

func (s *Server) adminCancelWatches(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs    []int64 `json:"ids"`
		Reason string  `json:"reason"`
	}
	if !decode(w, r, &body) {
		return
	}
	if len(body.IDs) == 0 || len(body.IDs) > maxBulk {
		badRequest(w, "ids must have 1 to %d entries", maxBulk)
		return
	}
	ctx, actor := r.Context(), principal(r).UserID
	done, err := s.d.Reads.CancelWatches(ctx, body.IDs)
	if err != nil {
		internal(w, r, "cancel watches", err)
		return
	}
	if done == nil {
		done = []int64{}
	}
	if len(done) > 0 {
		_ = s.d.Audit.Log(ctx, &actor, "watch.cancel_bulk", "watches", map[string]any{"ids": done, "reason": body.Reason})
	}
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": done})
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
	rows, err := s.d.Reads.AdminPollRuns(r.Context(), optStr(r, "provider"), optStr(r, "target"), okFilter, before, limit+1)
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

func (s *Server) adminPollErrors(w http.ResponseWriter, r *http.Request) {
	hours := 24
	if v := r.URL.Query().Get("hours"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 24*30 {
			badRequest(w, "hours must be 1 to 720")
			return
		}
		hours = n
	}
	rows, err := s.d.Reads.PollErrors(r.Context(), s.d.Now().Add(-time.Duration(hours)*time.Hour))
	if err != nil {
		internal(w, r, "poll errors", err)
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, g := range rows {
		items = append(items, map[string]any{"provider": g.Provider, "error": g.Error, "count": g.N, "last_at": g.LastAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"hours": hours, "items": items})
}

// ── settings ────────────────────────────────────────────────────────────────

// settingDef describes one editable app_settings key. Keys not listed here
// are read-only from the API. Defaults mirror the migration seeds / code
// defaults so the form can show them even when a row is missing.
type settingDef struct {
	Key     string `json:"key"`
	Type    string `json:"type"` // duration | number | integer
	Default any    `json:"default"`
	Min     any    `json:"min"`
	Max     any    `json:"max"`
	ZeroOff bool   `json:"zero_off"` // duration "0s" turns the feature off
	minDur  time.Duration
	minNum  float64
	maxNum  float64
}

func dur(key, def string, min time.Duration, zeroOff bool) settingDef {
	return settingDef{Key: key, Type: "duration", Default: def, Min: shortDur(min), ZeroOff: zeroOff, minDur: min}
}

// shortDur formats durations without trailing zero units: "1m", "2h", "1m30s".
func shortDur(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

func num(key string, def, min, max float64) settingDef {
	return settingDef{Key: key, Type: "number", Default: def, Min: min, Max: max, minNum: min, maxNum: max}
}

func integer(key string, def, min, max int) settingDef {
	return settingDef{Key: key, Type: "integer", Default: def, Min: min, Max: max, minNum: float64(min), maxNum: float64(max)}
}

var settingDefs = []settingDef{
	dur("gr.check_interval", "60s", time.Minute, false),
	num("gr.max_rps", 0.5, 0.01, 5),
	dur("nike.check_interval", "10m", time.Minute, false),
	num("nike.max_rps", 0.2, 0.01, 5),
	dur("alert_repeat", "10m", time.Minute, false),
	dur("heartbeat_every", "6h", 10*time.Minute, true),
	integer("quota.free.max_active_watches", 5, 1, 1000),
	dur("quota.free.min_check_interval", "60s", time.Minute, false),
	integer("retention.poll_runs_days", 30, 1, 3650),
	integer("retention.seat_snapshots_days", 180, 1, 3650),
	integer("retention.notifications_days", 90, 1, 3650),
}

func findSetting(key string) (settingDef, bool) {
	for _, d := range settingDefs {
		if d.Key == key {
			return d, true
		}
	}
	return settingDef{}, false
}

// check validates raw against the definition.
func (d settingDef) check(raw json.RawMessage) error {
	switch d.Type {
	case "duration":
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return errors.New(`must be a duration string like "90s" or "10m"`)
		}
		v, err := time.ParseDuration(s)
		if err != nil {
			return errors.New(`must be a duration string like "90s" or "10m"`)
		}
		if d.ZeroOff && v == 0 {
			return nil
		}
		if v < d.minDur {
			if d.ZeroOff {
				return fmt.Errorf(`must be "0s" (off) or at least %s`, d.minDur)
			}
			return fmt.Errorf("must be at least %s", d.minDur)
		}
	case "number":
		var f float64
		if err := json.Unmarshal(raw, &f); err != nil || f < d.minNum || f > d.maxNum {
			return fmt.Errorf("must be a number between %g and %g", d.minNum, d.maxNum)
		}
	case "integer":
		var n int
		if err := json.Unmarshal(raw, &n); err != nil || float64(n) < d.minNum || float64(n) > d.maxNum {
			return fmt.Errorf("must be an integer between %g and %g", d.minNum, d.maxNum)
		}
	}
	return nil
}

// validateSetting returns nil if key may be set to raw.
func validateSetting(key string, raw json.RawMessage) error {
	d, ok := findSetting(key)
	if !ok {
		return errors.New("unknown or read-only setting")
	}
	return d.check(raw)
}

type changedByJSON struct {
	UserID *int64  `json:"user_id"`
	Name   *string `json:"name"`
}

type settingJSON struct {
	settingDef
	Value     json.RawMessage `json:"value"` // null = not set, the default applies
	UpdatedAt *time.Time      `json:"updated_at"`
	UpdatedBy *changedByJSON  `json:"updated_by"`
}

func (s *Server) writeSettings(w http.ResponseWriter, r *http.Request) {
	rows, err := s.d.Reads.Settings(r.Context())
	if err != nil {
		internal(w, r, "settings", err)
		return
	}
	changes, err := s.d.Reads.SettingChanges(r.Context())
	if err != nil {
		internal(w, r, "setting changes", err)
		return
	}
	have := map[string]store.SettingRow{}
	for _, x := range rows {
		have[x.Key] = x
	}
	by := map[string]store.SettingChange{}
	for _, c := range changes {
		by[strings.TrimPrefix(c.Entity, "setting:")] = c
	}
	items := make([]settingJSON, 0, len(settingDefs))
	for _, d := range settingDefs {
		it := settingJSON{settingDef: d, Value: json.RawMessage("null")}
		if row, ok := have[d.Key]; ok {
			it.Value, it.UpdatedAt = row.Value, ptr(row.UpdatedAt)
		}
		if c, ok := by[d.Key]; ok {
			name := c.ActorUsername
			if name == nil {
				name = c.ActorFirstName
			}
			it.UpdatedBy = &changedByJSON{UserID: c.ActorUserID, Name: name}
		}
		items = append(items, it)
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
	ActorName   *string         `json:"actor_name"`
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
	var actor *int64
	if v := r.URL.Query().Get("actor"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			badRequest(w, "bad actor")
			return
		}
		actor = &id
	}
	rows, err := s.d.Reads.AdminAudit(r.Context(), actor, r.URL.Query().Get("action"), before, limit+1)
	if err != nil {
		internal(w, r, "audit", err)
		return
	}
	items := make([]auditJSON, 0, len(rows))
	for _, a := range rows {
		name := a.ActorUsername
		if name == nil {
			name = a.ActorFirstName
		}
		items = append(items, auditJSON{ID: a.ID, ActorUserID: a.ActorUserID, ActorName: name, Action: a.Action,
			Entity: a.Entity, Data: a.Data, At: a.At})
	}
	writeJSON(w, http.StatusOK, paginate(items, limit, func(a auditJSON) int64 { return a.ID }))
}

// ── broadcast ───────────────────────────────────────────────────────────────

const maxBroadcast = 1000

// adminBroadcast queues a system message for every reachable user (optionally
// one language) through the outbox, so the sender's rate limits apply.
// dry_run only counts recipients (the preview).
func (s *Server) adminBroadcast(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text   string `json:"text"`
		Lang   string `json:"lang"`
		DryRun bool   `json:"dry_run"`
	}
	if !decode(w, r, &body) {
		return
	}
	body.Text = strings.TrimSpace(body.Text)
	switch {
	case body.Text == "" || len([]rune(body.Text)) > maxBroadcast:
		badRequest(w, "text must be 1 to %d characters", maxBroadcast)
		return
	case body.Lang != "" && body.Lang != "en" && body.Lang != "ru" && body.Lang != "ka":
		badRequest(w, "lang must be en, ru, ka or empty")
		return
	}
	ctx := r.Context()
	if body.DryRun {
		n, err := s.d.Reads.BroadcastRecipients(ctx, body.Lang)
		if err != nil {
			internal(w, r, "broadcast recipients", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"recipients": n, "queued": false})
		return
	}
	payload, _ := json.Marshal(watch.Payload{Msg: i18n.M("broadcast", "text", body.Text)})
	n, err := s.d.Reads.Broadcast(ctx, body.Lang, payload)
	if err != nil {
		internal(w, r, "broadcast", err)
		return
	}
	actor := principal(r).UserID
	_ = s.d.Audit.Log(ctx, &actor, "broadcast.send", "notifications",
		map[string]any{"lang": body.Lang, "recipients": n, "text": body.Text})
	writeJSON(w, http.StatusOK, map[string]any{"recipients": n, "queued": true})
}
