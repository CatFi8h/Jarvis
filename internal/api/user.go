package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"time"

	"jarvis-bot/internal/auth"
	"jarvis-bot/internal/gr"
	"jarvis-bot/internal/i18n"
	platformlog "jarvis-bot/internal/platform/log"
	grprov "jarvis-bot/internal/providers/gr"
	nikeprov "jarvis-bot/internal/providers/nike"
	"jarvis-bot/internal/store"
	"jarvis-bot/internal/watch"
)

func logger() *slog.Logger { return platformlog.For("api") }

// ── views ───────────────────────────────────────────────────────────────────

type watchJSON struct {
	ID          int64           `json:"id"`
	Provider    string          `json:"provider"`
	Status      string          `json:"status"`
	Muted       bool            `json:"muted"`
	Available   bool            `json:"available"`
	LastResult  string          `json:"last_result"`
	Label       string          `json:"label"`
	CreatedAt   time.Time       `json:"created_at"`
	LastAlertAt *time.Time      `json:"last_alert_at"`
	LastChecked *time.Time      `json:"last_checked_at"`
	ExpiresOn   *string         `json:"expires_on"`
	Params      json.RawMessage `json:"params"`
	UserID      int64           `json:"user_id,omitempty"`
	TelegramID  int64           `json:"telegram_id,omitempty"`
	// gr fields (flattened for the Mini App)
	Route       string `json:"route,omitempty"`
	Dir         string `json:"dir,omitempty"`
	Date        string `json:"date,omitempty"`
	Target      string `json:"target,omitempty"`
	TrainNumber string `json:"train_number,omitempty"`
	DepTime     string `json:"dep_time,omitempty"`
	BookURL     string `json:"book_url,omitempty"`
}

func resultText(lang string, w store.Watch) string {
	if w.LastResultKey != nil {
		m := i18n.Msg{Key: *w.LastResultKey}
		_ = json.Unmarshal(w.LastResultArgs, &m.Args)
		return i18n.Render(lang, m)
	}
	if t := w.LastResultText(); t != "" {
		return t
	}
	return i18n.T(lang, "not_checked")
}

func (s *Server) watchView(lang string, w store.Watch, admin bool) watchJSON {
	v := watchJSON{
		ID: w.ID, Provider: w.Provider, Status: w.Status, Muted: w.Muted, Available: w.Available,
		LastResult: resultText(lang, w), CreatedAt: w.CreatedAt, LastAlertAt: w.LastAlertAt, Params: w.Params,
		Label: "#" + itoa(w.ID) + " " + w.Provider,
	}
	if len(v.Params) == 0 {
		v.Params = json.RawMessage("{}")
	}
	if w.ExpiresOn != nil {
		d := w.ExpiresOn.Format("2006-01-02")
		v.ExpiresOn = &d
	}
	if admin {
		v.UserID, v.TelegramID = w.UserID, w.TelegramID
	}
	switch w.Provider {
	case grprov.Name:
		var p grprov.Params
		if json.Unmarshal(w.Params, &p) == nil {
			v.Label = p.Label(w.ID)
			v.Route, v.Dir, v.Date, v.Target = grprov.RouteLabel(p.From, p.To), grprov.DirToken(p.From), p.Date, p.Target()
			v.TrainNumber, v.DepTime = p.TrainNo, p.DepTime
			if s.d.GR != nil {
				v.BookURL = s.d.GR.BookURL(lang, p.From, p.To, p.Date)
			}
		}
	case nikeprov.Name:
		var p nikeprov.Params
		if json.Unmarshal(w.Params, &p) == nil {
			v.Label = "#" + itoa(w.ID) + " 👟 " + p.StyleColor + " (" + p.SizesLabel() + ")"
		}
	}
	return v
}

// ── me ──────────────────────────────────────────────────────────────────────

type meJSON struct {
	auth.Principal
	Prefs struct {
		AlertsMuted  bool `json:"alerts_muted"`
		HeartbeatOff bool `json:"heartbeat_off"`
	} `json:"prefs"`
	Quota struct {
		MaxActiveWatches int `json:"max_active_watches"`
		ActiveWatches    int `json:"active_watches"`
	} `json:"quota"`
}

func (s *Server) me(r *http.Request) (meJSON, error) {
	p := principal(r)
	u, err := s.d.Users.ByID(r.Context(), p.UserID)
	if err != nil {
		return meJSON{}, err
	}
	var out meJSON
	out.Principal = p
	out.Lang, out.Role, out.Plan = u.Lang, u.Role, u.Plan
	out.Prefs.AlertsMuted, out.Prefs.HeartbeatOff = u.GrMuted, u.GrHeartbeatOff
	out.Quota.MaxActiveWatches = s.d.Quotas.MaxActiveWatches(r.Context(), u.Plan)
	out.Quota.ActiveWatches, err = s.d.Watches.CountAllActive(r.Context(), u.ID)
	return out, err
}

func (s *Server) getMe(w http.ResponseWriter, r *http.Request) {
	m, err := s.me(r)
	if err != nil {
		internal(w, r, "me", err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) patchMe(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Lang         *string `json:"lang"`
		AlertsMuted  *bool   `json:"alerts_muted"`
		HeartbeatOff *bool   `json:"heartbeat_off"`
	}
	if !decode(w, r, &body) {
		return
	}
	p, ctx := principal(r), r.Context()
	if body.Lang != nil && !i18n.Supported(*body.Lang) {
		badRequest(w, "lang must be en, ru or ka")
		return
	}
	var err error
	if body.Lang != nil {
		err = s.d.Users.SetLang(ctx, p.UserID, *body.Lang)
	}
	if err == nil && body.AlertsMuted != nil {
		err = s.d.Users.SetGRMuted(ctx, p.UserID, *body.AlertsMuted)
	}
	if err == nil && body.HeartbeatOff != nil {
		err = s.d.Users.SetGRHeartbeatOff(ctx, p.UserID, *body.HeartbeatOff)
	}
	if err != nil {
		internal(w, r, "patch me", err)
		return
	}
	s.getMe(w, r)
}

// ── meta, trains ────────────────────────────────────────────────────────────

func (s *Server) getMeta(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"directions": []gr.Direction{}, "min_date": "", "max_date": "",
		"providers": s.d.Providers, "app_url": s.d.AppURL(), "bot_username": s.d.BotName()}
	if s.d.GR != nil {
		out["directions"] = s.d.GR.Directions()
		out["min_date"], out["max_date"] = s.d.GR.DateRange()
	}
	if s.d.Providers == nil {
		out["providers"] = []string{}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) listTrains(w http.ResponseWriter, r *http.Request) {
	if s.d.GR == nil {
		writeErr(w, http.StatusNotFound, "provider_disabled", "gr is disabled")
		return
	}
	q := r.URL.Query()
	route, trains, err := s.d.GR.TrainsFor(principal(r).ChatID(), q.Get("dir"), q.Get("date"))
	switch {
	case err == nil:
	case gr.IsInvalid(err):
		badRequest(w, "%s", gr.Message(principal(r).Lang, err))
		return
	default:
		writeErr(w, http.StatusBadGateway, "upstream_failed", "gr.com.ge didn't answer: "+err.Error())
		return
	}
	if trains == nil {
		trains = []gr.TrainInfo{}
	}
	from, to, _ := grprov.ParseDirection(q.Get("dir"))
	writeJSON(w, http.StatusOK, map[string]any{"route": route, "date": q.Get("date"), "trains": trains,
		"book_url": s.d.GR.BookURL(principal(r).Lang, from, to, q.Get("date"))})
}

// ── watches ─────────────────────────────────────────────────────────────────

var watchStatuses = map[string][]string{
	"":          {store.StatusActive, store.StatusPaused},
	"active":    {store.StatusActive},
	"paused":    {store.StatusPaused},
	"expired":   {store.StatusExpired},
	"cancelled": {store.StatusCancelled},
	"all":       {store.StatusActive, store.StatusPaused, store.StatusExpired, store.StatusCancelled},
}

func (s *Server) listWatches(w http.ResponseWriter, r *http.Request) {
	statuses, ok := watchStatuses[r.URL.Query().Get("status")]
	if !ok {
		badRequest(w, "status must be active, paused, expired, cancelled or all")
		return
	}
	limit, before, ok := page(w, r)
	if !ok {
		return
	}
	p := principal(r)
	rows, err := s.d.Reads.UserWatches(r.Context(), p.UserID, statuses, before, limit+1)
	if err != nil {
		internal(w, r, "list watches", err)
		return
	}
	views := make([]watchJSON, 0, len(rows))
	for _, x := range rows {
		views = append(views, s.watchView(p.Lang, x, false))
	}
	s.fillLastChecked(r, rows, views)
	writeJSON(w, http.StatusOK, paginate(views, limit, func(v watchJSON) int64 { return v.ID }))
}

// fillLastChecked sets last_checked_at from the latest successful poll of
// each watch's target (one query per provider).
func (s *Server) fillLastChecked(r *http.Request, rows []store.Watch, views []watchJSON) {
	byProv := map[string][]string{}
	for _, x := range rows {
		byProv[x.Provider] = append(byProv[x.Provider], x.TargetKey)
	}
	last := map[string]time.Time{}
	for prov, keys := range byProv {
		m, err := s.d.Reads.LastPolls(r.Context(), prov, keys)
		if err != nil {
			logger().Warn("last polls", "err", err)
			continue
		}
		for k, t := range m {
			last[prov+"|"+k] = t
		}
	}
	for i, x := range rows {
		if t, ok := last[x.Provider+"|"+x.TargetKey]; ok {
			t := t
			views[i].LastChecked = &t
		}
	}
}

// ownWatch loads one of the caller's watches (another user's id → 404).
func (s *Server) ownWatch(w http.ResponseWriter, r *http.Request) (store.Watch, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return store.Watch{}, false
	}
	x, err := s.d.Watches.Get(r.Context(), principal(r).UserID, id)
	if errors.Is(err, store.ErrNotFound) {
		notFound(w, "watch")
		return store.Watch{}, false
	}
	if err != nil {
		internal(w, r, "get watch", err)
		return store.Watch{}, false
	}
	return x, true
}

func (s *Server) getWatch(w http.ResponseWriter, r *http.Request) {
	if x, ok := s.ownWatch(w, r); ok {
		v := []watchJSON{s.watchView(principal(r).Lang, x, false)}
		s.fillLastChecked(r, []store.Watch{x}, v)
		writeJSON(w, http.StatusOK, v[0])
	}
}

func (s *Server) createWatch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider string `json:"provider"`
		Params   struct {
			Dir         string `json:"dir"`
			Date        string `json:"date"`
			TrainNumber string `json:"train_number"`
			DepTime     string `json:"dep_time"`
		} `json:"params"`
	}
	if !decode(w, r, &body) {
		return
	}
	p, ctx := principal(r), r.Context()
	var id int64
	switch {
	case body.Provider == grprov.Name && s.d.GR != nil:
		sv, err := s.d.GR.CreateSearch(p.ChatID(), body.Params.Dir, body.Params.Date, body.Params.TrainNumber, body.Params.DepTime)
		var dup *gr.DuplicateError
		switch {
		case err == nil:
			id = sv.ID
		case errors.As(err, &dup):
			writeErr(w, http.StatusConflict, "already_exists", "you already watch this train (watch #"+itoa(dup.ID)+")")
			return
		case isQuota(err):
			q, _ := auth.AsQuota(err)
			writeErr(w, http.StatusConflict, auth.CodeQuotaExceeded, i18n.T(p.Lang, "quota_exceeded", "max", q.Limit))
			return
		case gr.IsInvalid(err):
			badRequest(w, "%s", gr.Message(p.Lang, err))
			return
		default:
			internal(w, r, "create watch", err)
			return
		}
	case body.Provider == nikeprov.Name && s.d.Nike != nil:
		if err := s.d.Nike.Subscribe(p.ChatID()); err != nil {
			if q, ok := auth.AsQuota(err); ok {
				writeErr(w, http.StatusConflict, auth.CodeQuotaExceeded, i18n.T(p.Lang, "quota_exceeded", "max", q.Limit))
				return
			}
			internal(w, r, "nike subscribe", err)
			return
		}
		ws, err := s.d.Watches.ListActiveByUser(ctx, p.UserID, nikeprov.Name)
		if err != nil || len(ws) == 0 {
			internal(w, r, "nike watch", err)
			return
		}
		id = ws[0].ID
	default:
		badRequest(w, "provider must be one of %v", s.d.Providers)
		return
	}
	x, err := s.d.Watches.Get(ctx, p.UserID, id)
	if err != nil {
		internal(w, r, "reload watch", err)
		return
	}
	writeJSON(w, http.StatusCreated, s.watchView(p.Lang, x, false))
}

func isQuota(err error) bool { _, ok := auth.AsQuota(err); return ok }

func (s *Server) patchWatch(w http.ResponseWriter, r *http.Request) {
	x, ok := s.ownWatch(w, r)
	if !ok {
		return
	}
	var body struct {
		Muted  *bool `json:"muted"`
		Paused *bool `json:"paused"`
	}
	if !decode(w, r, &body) {
		return
	}
	p, ctx := principal(r), r.Context()
	if body.Muted != nil {
		if _, err := s.d.Watches.SetMuted(ctx, p.UserID, x.ID, *body.Muted); err != nil {
			internal(w, r, "mute", err)
			return
		}
	}
	if body.Paused != nil {
		status := store.StatusActive
		if *body.Paused {
			status = store.StatusPaused
		}
		ok, err := s.d.Reads.SetWatchStatus(ctx, p.UserID, x.ID, status)
		if err != nil {
			internal(w, r, "pause", err)
			return
		}
		if !ok {
			writeErr(w, http.StatusConflict, "not_active", "only active or paused watches can be paused/resumed")
			return
		}
	}
	s.getWatch(w, r)
}

func (s *Server) deleteWatch(w http.ResponseWriter, r *http.Request) {
	x, ok := s.ownWatch(w, r)
	if !ok {
		return
	}
	switch x.Status {
	case store.StatusActive:
		if _, err := s.d.Watches.Cancel(r.Context(), principal(r).UserID, x.ID); err != nil {
			internal(w, r, "cancel", err)
			return
		}
	case store.StatusPaused:
		// Cancel only acts on active rows; resume, then cancel.
		_, _ = s.d.Reads.SetWatchStatus(r.Context(), principal(r).UserID, x.ID, store.StatusActive)
		_, _ = s.d.Watches.Cancel(r.Context(), principal(r).UserID, x.ID)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) checkWatch(w http.ResponseWriter, r *http.Request) {
	x, ok := s.ownWatch(w, r)
	if !ok {
		return
	}
	if x.Status != store.StatusActive {
		writeErr(w, http.StatusConflict, "not_active", "only active watches can be checked")
		return
	}
	res, err := s.d.Check.CheckNow(r.Context(), x.ID)
	if err != nil {
		internal(w, r, "check", err)
		return
	}
	if cr := res[x.ID]; errors.Is(cr.Err, watch.ErrProviderPaused) {
		writeErr(w, http.StatusServiceUnavailable, "provider_paused", i18n.T(principal(r).Lang, "watch.paused"))
		return
	}
	s.getWatch(w, r) // reload: the poll stored the fresh result
}

// ── history & availability ──────────────────────────────────────────────────

type point struct {
	T     time.Time `json:"t"`
	Free  int       `json:"free"`
	Price *float64  `json:"price"`
}

type series struct {
	Class  string  `json:"class"`
	Points []point `json:"points"`
}

func (s *Server) watchHistory(w http.ResponseWriter, r *http.Request) {
	x, ok := s.ownWatch(w, r)
	if !ok {
		return
	}
	now := s.d.Now()
	from, err1 := parseTime(r.URL.Query().Get("from"), now.Add(-30*24*time.Hour))
	to, err2 := parseTime(r.URL.Query().Get("to"), now)
	if err1 != nil || err2 != nil || !from.Before(to) {
		badRequest(w, "from/to must be RFC 3339 times or YYYY-MM-DD dates, from < to")
		return
	}
	var trainNo, depTime *string
	switch x.Provider {
	case grprov.Name:
		var p grprov.Params
		_ = json.Unmarshal(x.Params, &p)
		if p.TrainNo != "" {
			trainNo = &p.TrainNo
		} else if p.DepTime != "" {
			depTime = &p.DepTime
		}
	case nikeprov.Name:
		var p nikeprov.Params
		_ = json.Unmarshal(x.Params, &p)
		style := p.StyleColor
		trainNo = &style
	}
	rows, err := s.d.Reads.History(r.Context(), x.Provider, x.TargetKey, trainNo, depTime, from, to)
	if err != nil {
		internal(w, r, "history", err)
		return
	}
	out := []series{}
	for _, row := range rows {
		if len(out) == 0 || out[len(out)-1].Class != row.SeatClass {
			out = append(out, series{Class: row.SeatClass, Points: []point{}})
		}
		last := &out[len(out)-1]
		last.Points = append(last.Points, point{T: row.ObservedAt, Free: int(row.FreeSeats), Price: row.Price})
	}
	alerts, err := s.d.Reads.AlertTimes(r.Context(), x.ID, from, to)
	if err != nil {
		internal(w, r, "alert times", err)
		return
	}
	if alerts == nil {
		alerts = []time.Time{}
	}
	var lastPolled *time.Time
	if m, err := s.d.Reads.LastPolls(r.Context(), x.Provider, []string{x.TargetKey}); err == nil {
		if t, ok := m[x.TargetKey]; ok {
			lastPolled = &t
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"watch_id": x.ID, "from": from, "to": to, "series": out,
		"alerts": alerts, "last_polled_at": lastPolled})
}

const maxAvailabilityDays = 62

func (s *Server) availability(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, to, ok := grprov.ParseDirection(q.Get("dir"))
	if !ok || (q.Get("dir") != "tb" && q.Get("dir") != "bt") {
		badRequest(w, "dir must be tb or bt")
		return
	}
	d1, err1 := time.Parse("2006-01-02", q.Get("from"))
	d2, err2 := time.Parse("2006-01-02", q.Get("to"))
	if err1 != nil || err2 != nil || d2.Before(d1) || d2.Sub(d1) > maxAvailabilityDays*24*time.Hour {
		badRequest(w, "from/to must be dates (YYYY-MM-DD), from ≤ to, at most %d days apart", maxAvailabilityDays)
		return
	}
	var dates, keys []string
	col := map[string]int{}
	for d := d1; !d.After(d2); d = d.AddDate(0, 0, 1) {
		ds := d.Format("2006-01-02")
		col[grprov.TargetKey(from, to, ds)] = len(dates)
		dates = append(dates, ds)
		keys = append(keys, grprov.TargetKey(from, to, ds))
	}
	rows, err := s.d.Reads.LatestSeats(r.Context(), grprov.Name, keys)
	if err != nil {
		internal(w, r, "availability", err)
		return
	}
	type trainRow struct {
		TrainNo string `json:"train_no"`
		DepTime string `json:"dep_time"`
		Free    []*int `json:"free"`
	}
	byTrain := map[string]*trainRow{}
	for _, row := range rows {
		t, ok := byTrain[row.TrainNo]
		if !ok {
			t = &trainRow{TrainNo: row.TrainNo, DepTime: row.DepTime, Free: make([]*int, len(dates))}
			byTrain[row.TrainNo] = t
		}
		if t.DepTime == "" {
			t.DepTime = row.DepTime
		}
		i := col[row.TargetKey]
		if t.Free[i] == nil {
			t.Free[i] = new(int)
		}
		*t.Free[i] += int(row.FreeSeats)
	}
	trains := make([]*trainRow, 0, len(byTrain))
	for _, t := range byTrain {
		trains = append(trains, t)
	}
	sort.Slice(trains, func(i, j int) bool {
		if trains[i].DepTime != trains[j].DepTime {
			return trains[i].DepTime < trains[j].DepTime
		}
		return trains[i].TrainNo < trains[j].TrainNo
	})
	writeJSON(w, http.StatusOK, map[string]any{"dir": q.Get("dir"), "route": grprov.RouteLabel(from, to), "dates": dates, "trains": trains})
}

// ── notifications ───────────────────────────────────────────────────────────

type notificationJSON struct {
	ID        int64      `json:"id"`
	Kind      string     `json:"kind"`
	Status    string     `json:"status"`
	Text      string     `json:"text"`
	WatchID   *int64     `json:"watch_id"`
	CreatedAt time.Time  `json:"created_at"`
	SentAt    *time.Time `json:"sent_at"`
}

func (s *Server) listNotifications(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	s.writeNotifications(w, r, p.UserID, p.Lang)
}

// writeNotifications writes a page of userID's notifications rendered in lang.
func (s *Server) writeNotifications(w http.ResponseWriter, r *http.Request, userID int64, lang string) {
	limit, before, ok := page(w, r)
	if !ok {
		return
	}
	rows, err := s.d.Reads.UserNotifications(r.Context(), userID, before, limit+1)
	if err != nil {
		internal(w, r, "notifications", err)
		return
	}
	items := make([]notificationJSON, 0, len(rows))
	for _, n := range rows {
		var pl struct {
			watch.Payload
			Text string `json:"text"`
		}
		_ = json.Unmarshal(n.Payload, &pl)
		text := pl.Text
		if pl.Msg.Key != "" {
			text = i18n.Render(lang, pl.Msg)
		}
		items = append(items, notificationJSON{ID: n.ID, Kind: n.Kind, Status: n.Status, Text: text,
			WatchID: n.WatchID, CreatedAt: n.CreatedAt, SentAt: n.SentAt})
	}
	writeJSON(w, http.StatusOK, paginate(items, limit, func(n notificationJSON) int64 { return n.ID }))
}
