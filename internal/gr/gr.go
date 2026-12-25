// Package gr is the Georgian Railway feature of the bot: the /gr_* chat
// commands and the structured API the Mini App uses (api.go). It owns the
// gr-specific view of watches ("searches", see storage.go) but does no polling:
// internal/watch's scheduler polls gr.com.ge through internal/providers/gr and
// queues the alerts; this package asks it for on-demand checks.
//
// Every chat can run several concurrent searches (e.g. Tbilisi→Batumi 06:00 and
// 08:00, plus Batumi→Tbilisi next day), each created with /gr_search or from the
// Mini App and stored as a `watches` row.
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

	platformlog "jarvis-bot/internal/platform/log"
	grprov "jarvis-bot/internal/providers/gr"
	"jarvis-bot/internal/watch"
)

const name = grprov.Name

const maxSearchesPerChat = 10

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
func storageFailed(op string, err error) string {
	logger().Error("storage error", "op", op, "err", err)
	return "⚠️ Storage problem — please try again in a moment."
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
				s.LastResult = "fetch error: " + r.Err.Error()
			} else {
				s.LastResult, s.Available = r.Match.Summary, r.Match.Available
			}
		}
		out[i] = s
	}
	return out, res, nil
}

// statusFor formats one search's check result as a reply line.
func (a *App) statusFor(s Search, r watch.CheckResult) string {
	head := s.label()
	if r.Err != nil {
		return head + " — ⚠️ check failed: " + r.Err.Error()
	}
	d, _ := r.Match.Details.(grprov.MatchDetails)
	switch {
	case !d.Found:
		return head + " — ⚠️ " + d.Diag
	case r.Match.Available:
		return head + fmt.Sprintf(" — ✅ %d seats (%s)\nBook: %s", d.Total, d.Breakdown, d.BookURL)
	default:
		return head + " — no seats yet (sold out)"
	}
}

func (a *App) interval() time.Duration {
	ctx, cancel := opCtx()
	defer cancel()
	return a.check.Interval(ctx, name)
}

// ────────────────────────────── commands ───────────────────────────────────

const usage = "Usage:\n" +
	"/gr_trains <tb|bt> <date> — list trains & seats (tb = Tbilisi→Batumi, bt = Batumi→Tbilisi; date = YYYY-MM-DD, today, tomorrow)\n" +
	"/gr_search <tb|bt> <date> <HH:MM and/or train number> — start watching a train, e.g.\n" +
	"   /gr_search tb 2026-08-20 06:00\n" +
	"   /gr_search bt tomorrow 803\n" +
	"/gr_list — your active searches\n" +
	"/gr_cancel <id|all> — stop a search\n" +
	"/gr_check [id] — check now"

// parseDate accepts YYYY-MM-DD, "today", "tomorrow"; rejects past dates.
func parseDate(tok string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(tok))
	now := time.Now()
	switch t {
	case "today":
		return now.Format("2006-01-02"), nil
	case "tomorrow":
		return now.AddDate(0, 0, 1).Format("2006-01-02"), nil
	}
	d, err := time.Parse("2006-01-02", t)
	if err != nil {
		return "", fmt.Errorf("bad date %q — use YYYY-MM-DD, today or tomorrow", tok)
	}
	if d.Format("2006-01-02") < now.Format("2006-01-02") {
		return "", fmt.Errorf("date %s is in the past", tok)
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
			return "", "", fmt.Errorf("can't understand %q — expected HH:MM or a train number", t)
		}
	}
	if depTime == "" && trainNum == "" {
		return "", "", fmt.Errorf("give a departure time (HH:MM) and/or a train number")
	}
	return depTime, trainNum, nil
}

// Handle processes /gr_<action> commands for one chat.
func (a *App) Handle(chatID, action, args string) string {
	// pref runs a preference change and returns reply, or the storage error.
	pref := func(op string, fn func(context.Context) error, reply string) string {
		ctx, cancel := opCtx()
		defer cancel()
		if err := fn(ctx); err != nil {
			return storageFailed(op, err)
		}
		return reply
	}
	switch action {
	case "start":
		return pref("subscribe", func(ctx context.Context) error { return a.store.Subscribe(ctx, chatID) },
			"🚆 Subscribed to GR (Georgian Railway) alerts.\n\n"+usage)
	case "stop":
		return pref("mute", func(ctx context.Context) error { return a.store.SetMuted(ctx, chatID, true) },
			"🔕 GR seat alerts paused for this chat (searches keep running). /gr_continue to resume.")
	case "continue":
		return pref("unmute", func(ctx context.Context) error { return a.store.SetMuted(ctx, chatID, false) },
			"🔔 GR seat alerts resumed.")
	case "heartbeat_off":
		return pref("heartbeat off", func(ctx context.Context) error { return a.store.SetHeartbeatOff(ctx, chatID, true) },
			"⏱🚫 GR heartbeat off for this chat. (/gr_heartbeat_on to re-enable)")
	case "heartbeat_on":
		return pref("heartbeat on", func(ctx context.Context) error { return a.store.SetHeartbeatOff(ctx, chatID, false) },
			"⏱ GR heartbeat on for this chat.")
	case "trains":
		return a.handleTrains(chatID, args)
	case "search", "add":
		return a.handleSearch(chatID, args)
	case "list":
		return a.handleList(chatID)
	case "cancel", "del", "delete":
		return a.handleCancel(chatID, args)
	case "check":
		return a.handleCheck(chatID, args)
	case "status":
		return a.StatusLine(chatID)
	default:
		return ""
	}
}

// handleTrains lists the scheduled trains for a direction+date (full timetable
// from schedules/core, seats merged in from ticket-search where known).
func (a *App) handleTrains(chatID, args string) string {
	toks := strings.Fields(args)
	if len(toks) < 2 {
		return "⚠️ " + usage
	}
	from, to, ok := grprov.ParseDirection(toks[0])
	if !ok {
		return "⚠️ Bad direction — use tb (Tbilisi→Batumi) or bt (Batumi→Tbilisi)."
	}
	date, err := parseDate(toks[1])
	if err != nil {
		return "⚠️ " + err.Error()
	}
	trains, err := a.trains(chatID, from, to, date)
	if err != nil {
		return "⚠️ " + err.Error()
	}
	if len(trains) == 0 {
		return fmt.Sprintf("No trains returned for %s on %s.", grprov.RouteLabel(from, to), date)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "🚆 %s on %s:\n", grprov.RouteLabel(from, to), date)
	for i := range trains {
		t := &trains[i]
		var seats string
		switch {
		case !t.SeatsKnown:
			seats = "seats unknown (sales may not be open)"
		case t.TotalSeats > 0:
			parts := make([]string, 0, len(t.Classes))
			for _, c := range t.Classes {
				parts = append(parts, fmt.Sprintf("%s: %d @ %g %s", c.Name, c.Seats, c.Price, c.Currency))
			}
			seats = fmt.Sprintf("%d seats (%s)", t.TotalSeats, strings.Join(parts, ", "))
		default:
			seats = "sold out"
		}
		arrive := ""
		if t.ArrTime != "" {
			arrive = " → " + t.ArrTime
		}
		origin := ""
		if t.Origin != "" {
			origin = " (from " + t.Origin + ")"
		}
		watched := ""
		if t.Watched {
			watched = " 👁"
		}
		fmt.Fprintf(&sb, "N%d @ %s%s%s — %s%s\n", t.Number, t.DepTime, arrive, origin, seats, watched)
	}
	sb.WriteString("\nStart watching one: /gr_search " + grprov.DirToken(from) + " " + date + " <HH:MM or train number>")
	return sb.String()
}

// handleSearch creates a new search for this chat and checks it immediately.
func (a *App) handleSearch(chatID, args string) string {
	toks := strings.Fields(args)
	if len(toks) < 3 {
		return "⚠️ " + usage
	}
	from, to, ok := grprov.ParseDirection(toks[0])
	if !ok {
		return "⚠️ Bad direction — use tb (Tbilisi→Batumi) or bt (Batumi→Tbilisi)."
	}
	date, err := parseDate(toks[1])
	if err != nil {
		return "⚠️ " + err.Error()
	}
	depTime, trainNum, err := parseTarget(toks[2:])
	if err != nil {
		return "⚠️ " + err.Error()
	}

	s, dup, err := a.addSearch(chatID, from, to, date, depTime, trainNum)
	switch {
	case errors.Is(err, errLimit):
		return fmt.Sprintf("⚠️ Limit of %d active searches per chat reached. /gr_cancel one first.", maxSearchesPerChat)
	case err != nil:
		return storageFailed("add search", err)
	case dup:
		return fmt.Sprintf("You already watch this train — search #%d.", s.ID)
	}

	// Immediate first check so the user sees the current state.
	var now string
	if _, res, err := a.checkSearches([]Search{s}); err != nil {
		now = "⚠️ check failed: " + err.Error()
	} else {
		now = a.statusFor(s, res[s.ID])
	}
	return fmt.Sprintf("🔍 Search #%d started: %s %s %s, checking every %s.\n\nRight now: %s",
		s.ID, grprov.RouteLabel(from, to), date, s.targetShort(), a.interval(), now)
}

func (a *App) handleList(chatID string) string {
	ctx, cancel := opCtx()
	defer cancel()
	list, err := a.store.ChatSearches(ctx, chatID)
	if err != nil {
		return storageFailed("list searches", err)
	}
	if len(list) == 0 {
		return "No active searches. Start one:\n\n" + usage
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Your active searches (%d):\n", len(list))
	for i := range list {
		s := &list[i]
		res := s.LastResult
		if res == "" {
			res = "not checked yet"
		}
		fmt.Fprintf(&sb, "%s — %s\n", s.label(), res)
	}
	sb.WriteString("\n/gr_cancel <id> to stop one, /gr_check <id> to check now")
	return sb.String()
}

func (a *App) handleCancel(chatID, args string) string {
	arg := strings.ToLower(strings.TrimSpace(args))
	if arg == "" {
		return "⚠️ Usage: /gr_cancel <id|all> — see ids in /gr_list"
	}
	ctx, cancel := opCtx()
	defer cancel()
	if arg == "all" {
		n, err := a.store.CancelAllSearches(ctx, chatID)
		if err != nil {
			return storageFailed("cancel all", err)
		}
		if n == 0 {
			return "No active searches to cancel."
		}
		return fmt.Sprintf("🗑 Cancelled %d search(es).", n)
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(arg, "#"), 10, 64)
	if err != nil {
		return "⚠️ Bad id — use a number from /gr_list, or 'all'."
	}
	s, ok, err := a.store.CancelSearch(ctx, chatID, id)
	if err != nil {
		return storageFailed("cancel", err)
	}
	if !ok {
		return fmt.Sprintf("Search #%d not found among your searches. /gr_list to see them.", id)
	}
	return fmt.Sprintf("🗑 Search #%d (%s %s %s) cancelled.", s.ID, grprov.RouteLabel(s.FromCode, s.ToCode), s.Date, s.targetShort())
}

// handleCheck polls now: one search by id, or all of this chat's searches
// (one request per route+date).
func (a *App) handleCheck(chatID, args string) string {
	ctx, cancel := opCtx()
	list, err := a.store.ChatSearches(ctx, chatID)
	cancel()
	if err != nil {
		return storageFailed("list searches", err)
	}
	if arg := strings.TrimSpace(args); arg != "" {
		id, err := strconv.ParseInt(strings.TrimPrefix(arg, "#"), 10, 64)
		if err != nil {
			return "⚠️ Bad id — use a number from /gr_list."
		}
		var one []Search
		for _, s := range list {
			if s.ID == id {
				one = append(one, s)
			}
		}
		if len(one) == 0 {
			return fmt.Sprintf("Search #%d not found among your searches.", id)
		}
		list = one
	}
	if len(list) == 0 {
		return "No active searches to check. Start one:\n\n" + usage
	}
	_, res, err := a.checkSearches(list)
	if err != nil {
		return "⚠️ Check failed: " + err.Error()
	}
	var sb strings.Builder
	sb.WriteString("Checked now:\n")
	for _, s := range list {
		sb.WriteString(a.statusFor(s, res[s.ID]) + "\n")
	}
	return strings.TrimSpace(sb.String())
}

// StatusLine reports the GR state for a chat.
func (a *App) StatusLine(chatID string) string {
	ps, _ := a.check.State(name)
	when := "never"
	if !ps.LastPoll.IsZero() {
		when = ps.LastPoll.Format("15:04:05") + fmt.Sprintf(" (%s ago)", time.Since(ps.LastPoll).Round(time.Second))
	}
	ctx, cancel := opCtx()
	defer cancel()
	p, err := a.store.Prefs(ctx, chatID)
	if err != nil {
		return storageFailed("prefs", err)
	}
	list, err := a.store.ChatSearches(ctx, chatID)
	if err != nil {
		return storageFailed("list searches", err)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "🚆 GR — %d active search(es), poll every %s\nPolls: %d\nLast: %s\n",
		len(list), a.check.Interval(ctx, name), ps.Polls, when)
	if ps.Breaker == watch.BreakerOpen {
		fmt.Fprintf(&sb, "⚠️ gr.com.ge polling paused after repeated failures until %s\n", ps.OpenUntil.Format("15:04"))
	}
	for i := range list {
		s := &list[i]
		res := s.LastResult
		if res == "" {
			res = "not checked yet"
		}
		fmt.Fprintf(&sb, "%s — %s\n", s.label(), res)
	}
	fmt.Fprintf(&sb, "Your subscription: %s | alerts: %s | heartbeat: %s",
		onoff(p.Subscribed), onoff(p.Subscribed && !p.Muted), onoff(p.Subscribed && !p.HeartbeatOff))
	return sb.String()
}

func onoff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// errLimit means the chat already runs maxSearchesPerChat searches.
var errLimit = errors.New("search limit reached")

// addSearch creates a search for the chat unless an identical one is active
// (then it returns that one with dup=true) or the chat is at its limit
// (errLimit). Creating a search also subscribes the chat and unmutes alerts,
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
	if len(existing) >= maxSearchesPerChat {
		return Search{}, false, errLimit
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
