// Package gr is the Georgian Railway feature of the bot: the /gr_* chat
// commands and the structured API the Mini App uses (api.go). It owns the
// gr-specific view of watches ("searches", see storage.go) but does no polling:
// internal/watch's scheduler polls gr.com.ge through internal/providers/gr and
// queues the alerts; this package asks it for on-demand checks.
//
// Every chat can run several concurrent searches (e.g. Tbilisi→Batumi 06:00 and
// 08:00, plus Batumi→Tbilisi next day), each created with /gr_search or from the
// Mini App and stored as a `watches` row. Replies are rendered in the caller's
// language (internal/i18n).
package gr

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"jarvis-bot/internal/auth"
	"jarvis-bot/internal/i18n"
	platformlog "jarvis-bot/internal/platform/log"
	grprov "jarvis-bot/internal/providers/gr"
	"jarvis-bot/internal/watch"
)

const name = grprov.Name

// Checker is what the commands need from the watch scheduler.
type Checker interface {
	CheckNow(ctx context.Context, ids ...int64) (map[int64]watch.CheckResult, error)
	Interval(ctx context.Context, provider string) time.Duration
	State(provider string) (watch.ProviderState, bool)
}

// App serves the gr commands and Mini App API.
type App struct {
	prov  *grprov.Provider
	store Store
	check Checker
}

// New builds the gr app.
func New(prov *grprov.Provider, st Store, check Checker) *App {
	return &App{prov: prov, store: st, check: check}
}

// Name is the command namespace ("gr" → /gr_*).
func (a *App) Name() string { return name }

// storeTimeout bounds one persistence call; checkTimeout covers an on-demand
// poll (rate-limit wait + request).
const (
	storeTimeout = 10 * time.Second
	checkTimeout = 60 * time.Second
)

func opCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), storeTimeout)
}

func logger() *slog.Logger { return platformlog.For(name) }

// storageFailed logs a persistence error and returns the user-facing reply.
func storageFailed(lang, op string, err error) string {
	logger().Error("storage error", "op", op, "err", err)
	return i18n.T(lang, "storage_error")
}

// userError is an input problem with a translatable message; Error() is the
// English text (used by the Mini App API).
type userError struct{ msg i18n.Msg }

func (e *userError) Error() string { return i18n.Render(i18n.Default, e.msg) }

func userErr(key string, kv ...any) error { return &userError{i18n.M(key, kv...)} }

// errText renders err in lang (translated when it's a userError).
func errText(lang string, err error) string {
	var ue *userError
	if errors.As(err, &ue) {
		return i18n.Render(lang, ue.msg)
	}
	if errors.Is(err, watch.ErrProviderPaused) {
		return i18n.T(lang, "watch.paused")
	}
	return err.Error()
}

// Subscribe opts a chat in to GR (bootstrap via TELEGRAM_CHAT_ID).
func (a *App) Subscribe(chatID string) error {
	ctx, cancel := opCtx()
	defer cancel()
	return a.store.Subscribe(ctx, chatID)
}

// checkSearches polls the given searches now and returns them with fresh
// results, in the same order.
func (a *App) checkSearches(list []Search) ([]Search, map[int64]watch.CheckResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	ids := make([]int64, 0, len(list))
	for _, s := range list {
		ids = append(ids, s.ID)
	}
	res, err := a.check.CheckNow(ctx, ids...)
	if err != nil {
		return list, res, err
	}
	out := make([]Search, len(list))
	for i, s := range list {
		if r, ok := res[s.ID]; ok {
			if r.Err != nil {
				s.LastResultMsg = i18n.M("watch.fetch_error", "error", r.Err.Error())
			} else {
				s.LastResultMsg, s.Available = r.Match.Msg, r.Match.Available
			}
			s.LastResult = i18n.Render(i18n.Default, s.LastResultMsg)
		}
		out[i] = s
	}
	return out, res, nil
}

// statusFor formats one search's check result as a reply line.
func (a *App) statusFor(lang string, s Search, r watch.CheckResult) string {
	head := s.label()
	if r.Err != nil {
		return i18n.T(lang, "gr.st.failed", "head", head, "error", errText(lang, r.Err))
	}
	d, _ := r.Match.Details.(grprov.MatchDetails)
	switch {
	case !d.Found:
		return i18n.T(lang, "gr.st.diag", "head", head, "diag", d.Diag)
	case r.Match.Available:
		return i18n.T(lang, "gr.st.available", "head", head, "total", d.Total,
			"breakdown", grprov.BreakdownArg(d.Breakdown), "url", watch.LocalizeLink(d.BookURL, lang))
	default:
		return i18n.T(lang, "gr.st.sold_out", "head", head)
	}
}

func (a *App) interval() time.Duration {
	ctx, cancel := opCtx()
	defer cancel()
	return a.check.Interval(ctx, name)
}

// ────────────────────────────── commands ───────────────────────────────────

// parseDate accepts YYYY-MM-DD, "today", "tomorrow"; rejects past dates.
func parseDate(tok string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(tok))
	now := time.Now()
	today := grprov.Today(now)
	switch t {
	case "today":
		return today, nil
	case "tomorrow":
		d, _ := time.Parse("2006-01-02", today)
		return d.AddDate(0, 0, 1).Format("2006-01-02"), nil
	}
	d, err := time.Parse("2006-01-02", t)
	if err != nil {
		return "", userErr("gr.date_bad", "date", tok)
	}
	if d.Format("2006-01-02") < today {
		return "", userErr("gr.date_past", "date", tok)
	}
	// Sales are open only this far ahead; a later date can't be bought or
	// watched usefully (the search has no trains yet).
	if last := grprov.LastSaleDate(now); d.Format("2006-01-02") > last {
		return "", userErr("gr.date_too_far", "date", tok, "max", last, "days", grprov.SalesWindowDays)
	}
	return d.Format("2006-01-02"), nil
}

var timeTokRe = regexp.MustCompile(`^\d{1,2}:\d{2}$`)
var numTokRe = regexp.MustCompile(`^n?\d{1,5}$`)

// parseTarget classifies trailing tokens into departure time and train number.
func parseTarget(toks []string) (depTime, trainNum string, err error) {
	for _, t := range toks {
		lt := strings.ToLower(strings.TrimSpace(t))
		switch {
		case timeTokRe.MatchString(lt):
			depTime = grprov.NormHHMM(lt)
		case numTokRe.MatchString(lt):
			trainNum = strings.TrimPrefix(lt, "n")
		default:
			return "", "", userErr("gr.target_bad", "token", t)
		}
	}
	if depTime == "" && trainNum == "" {
		return "", "", userErr("gr.target_missing")
	}
	return depTime, trainNum, nil
}

// Handle processes /gr_<action> commands for one chat, replying in lang.
func (a *App) Handle(lang, chatID, action, args string) string {
	t := func(key string, kv ...any) string { return i18n.T(lang, key, kv...) }
	usage := t("gr.usage")
	// pref runs a preference change and returns reply, or the storage error.
	pref := func(op string, fn func(context.Context) error, reply string) string {
		ctx, cancel := opCtx()
		defer cancel()
		if err := fn(ctx); err != nil {
			return storageFailed(lang, op, err)
		}
		return reply
	}
	switch action {
	case "start":
		return pref("subscribe", func(ctx context.Context) error { return a.store.Subscribe(ctx, chatID) },
			t("gr.subscribed", "usage", usage))
	case "stop":
		return pref("mute", func(ctx context.Context) error { return a.store.SetMuted(ctx, chatID, true) }, t("gr.muted"))
	case "continue":
		return pref("unmute", func(ctx context.Context) error { return a.store.SetMuted(ctx, chatID, false) }, t("gr.unmuted"))
	case "heartbeat_off":
		return pref("heartbeat off", func(ctx context.Context) error { return a.store.SetHeartbeatOff(ctx, chatID, true) }, t("gr.heartbeat_off"))
	case "heartbeat_on":
		return pref("heartbeat on", func(ctx context.Context) error { return a.store.SetHeartbeatOff(ctx, chatID, false) }, t("gr.heartbeat_on"))
	case "trains":
		return a.handleTrains(lang, chatID, args)
	case "search", "add":
		return a.handleSearch(lang, chatID, args)
	case "list":
		return a.handleList(lang, chatID)
	case "cancel", "del", "delete":
		return a.handleCancel(lang, chatID, args)
	case "check":
		return a.handleCheck(lang, chatID, args)
	case "status":
		return a.StatusLine(lang, chatID)
	default:
		return ""
	}
}

// handleTrains lists the scheduled trains for a direction+date (full timetable
// from schedules/core, seats merged in from ticket-search where known).
func (a *App) handleTrains(lang, chatID, args string) string {
	t := func(key string, kv ...any) string { return i18n.T(lang, key, kv...) }
	toks := strings.Fields(args)
	if len(toks) < 2 {
		return t("gr.bad_usage", "usage", t("gr.usage"))
	}
	from, to, ok := grprov.ParseDirection(toks[0])
	if !ok {
		return t("gr.bad_direction")
	}
	date, err := parseDate(toks[1])
	if err != nil {
		return t("gr.error", "error", errText(lang, err))
	}
	trains, err := a.trains(chatID, from, to, date)
	if err != nil {
		return t("gr.error", "error", errText(lang, err))
	}
	route := grprov.RouteLabel(from, to)
	if len(trains) == 0 {
		return t("gr.no_trains", "route", route, "date", date)
	}
	var sb strings.Builder
	sb.WriteString(t("gr.trains.header", "route", route, "date", date) + "\n")
	for i := range trains {
		tr := &trains[i]
		var seats string
		switch {
		case !tr.SeatsKnown:
			seats = t("gr.trains.seats_unknown")
		case tr.TotalSeats > 0:
			parts := make([]string, 0, len(tr.Classes))
			for _, c := range tr.Classes {
				parts = append(parts, fmt.Sprintf("%s: %d @ %g %s", c.Name, c.Seats, c.Price, c.Currency))
			}
			seats = t("gr.trains.seats", "total", tr.TotalSeats, "classes", strings.Join(parts, ", "))
		default:
			seats = t("gr.trains.sold_out")
		}
		arrive, origin, watched := "", "", ""
		if tr.ArrTime != "" {
			arrive = t("gr.trains.arrive", "time", tr.ArrTime)
		}
		if tr.Origin != "" {
			origin = t("gr.trains.origin", "origin", tr.Origin)
		}
		if tr.Watched {
			watched = " 👁"
		}
		sb.WriteString(t("gr.trains.line", "train", tr.Number, "time", tr.DepTime, "arrive", arrive,
			"origin", origin, "seats", seats, "watched", watched) + "\n")
	}
	sb.WriteString("\n" + t("gr.trains.footer", "dir", grprov.DirToken(from), "date", date))
	return sb.String()
}

// handleSearch creates a new search for this chat and checks it immediately.
func (a *App) handleSearch(lang, chatID, args string) string {
	t := func(key string, kv ...any) string { return i18n.T(lang, key, kv...) }
	toks := strings.Fields(args)
	if len(toks) < 3 {
		return t("gr.bad_usage", "usage", t("gr.usage"))
	}
	from, to, ok := grprov.ParseDirection(toks[0])
	if !ok {
		return t("gr.bad_direction")
	}
	date, err := parseDate(toks[1])
	if err != nil {
		return t("gr.error", "error", errText(lang, err))
	}
	depTime, trainNum, err := parseTarget(toks[2:])
	if err != nil {
		return t("gr.error", "error", errText(lang, err))
	}

	s, dup, err := a.addSearch(chatID, from, to, date, depTime, trainNum)
	switch {
	case isQuota(err):
		q, _ := auth.AsQuota(err)
		return t("quota_exceeded", "max", q.Limit)
	case err != nil:
		return storageFailed(lang, "add search", err)
	case dup:
		return t("gr.duplicate", "id", s.ID)
	}

	// Immediate first check so the user sees the current state.
	var now string
	if _, res, err := a.checkSearches([]Search{s}); err != nil {
		now = t("gr.st.failed", "head", s.label(), "error", errText(lang, err))
	} else {
		now = a.statusFor(lang, s, res[s.ID])
	}
	return t("gr.started", "id", s.ID, "route", grprov.RouteLabel(from, to), "date", date,
		"target", s.targetShort(), "interval", a.interval(), "now", now)
}

func (a *App) handleList(lang, chatID string) string {
	t := func(key string, kv ...any) string { return i18n.T(lang, key, kv...) }
	ctx, cancel := opCtx()
	defer cancel()
	list, err := a.store.ChatSearches(ctx, chatID)
	if err != nil {
		return storageFailed(lang, "list searches", err)
	}
	if len(list) == 0 {
		return t("gr.list.empty", "usage", t("gr.usage"))
	}
	var sb strings.Builder
	sb.WriteString(t("gr.list.header", "n", len(list)) + "\n")
	for i := range list {
		s := &list[i]
		sb.WriteString(t("gr.list.line", "label", s.label(), "result", s.resultText(lang)) + "\n")
	}
	sb.WriteString("\n" + t("gr.list.footer"))
	return sb.String()
}

func (a *App) handleCancel(lang, chatID, args string) string {
	t := func(key string, kv ...any) string { return i18n.T(lang, key, kv...) }
	arg := strings.ToLower(strings.TrimSpace(args))
	if arg == "" {
		return t("gr.cancel.usage")
	}
	ctx, cancel := opCtx()
	defer cancel()
	if arg == "all" {
		n, err := a.store.CancelAllSearches(ctx, chatID)
		if err != nil {
			return storageFailed(lang, "cancel all", err)
		}
		if n == 0 {
			return t("gr.cancel.none")
		}
		return t("gr.cancel.all", "n", n)
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(arg, "#"), 10, 64)
	if err != nil {
		return t("gr.cancel.bad_id")
	}
	s, ok, err := a.store.CancelSearch(ctx, chatID, id)
	if err != nil {
		return storageFailed(lang, "cancel", err)
	}
	if !ok {
		return t("gr.cancel.not_found", "id", id)
	}
	return t("gr.cancel.done", "id", s.ID, "route", grprov.RouteLabel(s.FromCode, s.ToCode), "date", s.Date, "target", s.targetShort())
}

// handleCheck polls now: one search by id, or all of this chat's searches
// (one request per route+date).
func (a *App) handleCheck(lang, chatID, args string) string {
	t := func(key string, kv ...any) string { return i18n.T(lang, key, kv...) }
	ctx, cancel := opCtx()
	list, err := a.store.ChatSearches(ctx, chatID)
	cancel()
	if err != nil {
		return storageFailed(lang, "list searches", err)
	}
	if arg := strings.TrimSpace(args); arg != "" {
		id, err := strconv.ParseInt(strings.TrimPrefix(arg, "#"), 10, 64)
		if err != nil {
			return t("gr.check.bad_id")
		}
		var one []Search
		for _, s := range list {
			if s.ID == id {
				one = append(one, s)
			}
		}
		if len(one) == 0 {
			return t("gr.check.not_found", "id", id)
		}
		list = one
	}
	if len(list) == 0 {
		return t("gr.check.none", "usage", t("gr.usage"))
	}
	_, res, err := a.checkSearches(list)
	if err != nil {
		return t("gr.check.error", "error", errText(lang, err))
	}
	var sb strings.Builder
	sb.WriteString(t("gr.check.header") + "\n")
	for _, s := range list {
		sb.WriteString(a.statusFor(lang, s, res[s.ID]) + "\n")
	}
	return strings.TrimSpace(sb.String())
}

// StatusLine reports the GR state for a chat, in lang.
func (a *App) StatusLine(lang, chatID string) string {
	t := func(key string, kv ...any) string { return i18n.T(lang, key, kv...) }
	ps, _ := a.check.State(name)
	when := t("never")
	if !ps.LastPoll.IsZero() {
		when = t("ago", "time", ps.LastPoll.Format("15:04:05"), "ago", time.Since(ps.LastPoll).Round(time.Second))
	}
	ctx, cancel := opCtx()
	defer cancel()
	p, err := a.store.Prefs(ctx, chatID)
	if err != nil {
		return storageFailed(lang, "prefs", err)
	}
	list, err := a.store.ChatSearches(ctx, chatID)
	if err != nil {
		return storageFailed(lang, "list searches", err)
	}
	var sb strings.Builder
	sb.WriteString(t("gr.status.head", "n", len(list), "interval", a.check.Interval(ctx, name), "polls", ps.Polls, "last", when) + "\n")
	if ps.Breaker == watch.BreakerOpen {
		sb.WriteString(t("gr.status.paused", "until", ps.OpenUntil.Format("15:04")) + "\n")
	}
	for i := range list {
		s := &list[i]
		sb.WriteString(t("gr.list.line", "label", s.label(), "result", s.resultText(lang)) + "\n")
	}
	onoff := func(on bool) string {
		if on {
			return t("on")
		}
		return t("off")
	}
	sb.WriteString(t("gr.status.prefs", "sub", onoff(p.Subscribed), "alerts", onoff(p.Subscribed && !p.Muted),
		"hb", onoff(p.Subscribed && !p.HeartbeatOff)))
	return sb.String()
}

func isQuota(err error) bool { _, ok := auth.AsQuota(err); return ok }

// addSearch creates a search for the chat unless an identical one is active
// (then it returns that one with dup=true); the store enforces the plan's
// quota (auth.QuotaError). Creating a search also subscribes the chat and unmutes alerts,
// as /gr_start does.
func (a *App) addSearch(chatID, from, to, date, depTime, trainNum string) (s Search, dup bool, err error) {
	ctx, cancel := opCtx()
	defer cancel()
	existing, err := a.store.ChatSearches(ctx, chatID)
	if err != nil {
		return Search{}, false, err
	}
	for _, ex := range existing {
		if ex.FromCode == from && ex.Date == date && ex.DepTime == depTime && ex.TrainNum == trainNum {
			return ex, true, nil
		}
	}
	if err := a.store.Subscribe(ctx, chatID); err != nil {
		return Search{}, false, err
	}
	s, err = a.store.AddSearch(ctx, Search{
		ChatID:   chatID,
		FromCode: from,
		ToCode:   to,
		Date:     date,
		DepTime:  depTime,
		TrainNum: trainNum,
	})
	return s, false, err
}

// trains lists a route+date's trains and marks the ones the chat watches.
func (a *App) trains(chatID, from, to, date string) ([]grprov.TrainInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	trains, err := a.prov.Trains(ctx, from, to, date)
	if err != nil {
		return nil, err
	}
	// A storage hiccup only loses the 👁 marks.
	mine, err := a.store.ChatSearches(ctx, chatID)
	if err != nil {
		logger().Error("storage error", "op", "list searches", "err", err)
	}
	for i := range trains {
		t := &trains[i]
		for j := range mine {
			s := &mine[j]
			if s.FromCode != from || s.Date != date {
				continue
			}
			if (s.TrainNum != "" && s.TrainNum == strconv.Itoa(t.Number)) ||
				(s.TrainNum == "" && s.DepTime != "" && s.DepTime == t.DepTime) {
				t.Watched, t.WatchID = true, s.ID
				break
			}
		}
	}
	sort.SliceStable(trains, func(i, j int) bool { return trains[i].DepTime < trains[j].DepTime })
	return trains, nil
}
