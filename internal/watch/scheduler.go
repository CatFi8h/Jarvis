package watch

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"

	"jarvis-bot/internal/i18n"
	platformlog "jarvis-bot/internal/platform/log"
)

// Watch is an active watch as the scheduler sees it. Muted and HeartbeatOff
// are effective values (the watch's own flags combined with the owner's
// provider-level preferences).
type Watch struct {
	ID            int64
	UserID        int64
	TelegramID    int64
	Provider      string
	TargetKey     string
	Params        json.RawMessage
	Muted         bool
	HeartbeatOff  bool
	Available     bool
	LastResult    string
	LastResultMsg i18n.Msg // translatable last result (Key empty if unknown)
	LastAlertAt   *time.Time
	Warned        bool
}

// PollRun is one poll attempt (poll_runs row).
type PollRun struct {
	Provider   string
	TargetKey  string
	StartedAt  time.Time
	Duration   time.Duration
	HTTPStatus int // 0 = unknown
	OK         bool
	Err        string
}

// SnapKey identifies a seat_snapshots series within a target.
type SnapKey struct{ TrainNo, Class string }

// Notification kinds.
const (
	KindAlert     = "alert"
	KindHeartbeat = "heartbeat"
	KindSystem    = "system"
)

// Notification is a row for the outbox (notifications table). The sender
// renders Msg in the recipient's language; Link becomes a button.
type Notification struct {
	UserID   int64
	WatchID  *int64
	Kind     string
	Msg      i18n.Msg
	Link     string // may contain {lang} (see LocalizeLink)
	LinkHint string // button label detail, e.g. "N812 17:10"
}

// Store is the persistence the scheduler needs.
type Store interface {
	ActiveWatches(ctx context.Context) ([]Watch, error)
	WatchByID(ctx context.Context, id int64) (Watch, error)
	ExpireBefore(ctx context.Context, day time.Time) ([]Watch, error)
	RecordPoll(ctx context.Context, r PollRun) error
	LatestSnapshots(ctx context.Context, provider, target string) (map[SnapKey]int, error)
	InsertSnapshots(ctx context.Context, provider, target string, at time.Time, items []SeatItem) error
	UpdateResult(ctx context.Context, id int64, summary string, msg i18n.Msg, available bool) error
	SetLastAlert(ctx context.Context, id int64, at time.Time) error
	SetWarned(ctx context.Context, id int64, warned bool) error
	Notify(ctx context.Context, n Notification) error
}

// Settings reads tunables (app_settings).
type Settings interface {
	Duration(ctx context.Context, key string, def time.Duration) time.Duration
	Float(ctx context.Context, key string, def float64) float64
}

// Defaults when a setting is missing.
var defaultIntervals = map[string]time.Duration{"gr": time.Minute, "nike": 10 * time.Minute}

const (
	defaultInterval    = 5 * time.Minute
	minInterval        = time.Minute // never poll a target more often than this
	defaultMaxRPS      = 0.5
	defaultAlertRepeat = 10 * time.Minute
	pollTimeout        = 45 * time.Second
	tickEvery          = 5 * time.Second
)

// tbilisi is the business time zone for watch dates (expiry).
var tbilisi = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Tbilisi"); err == nil {
		return loc
	}
	return time.FixedZone("GET", 4*60*60)
}()

type tkey struct{ provider, target string }

type targetState struct {
	nextDue  time.Time
	failures int
}

// ProviderState is a provider's runtime state (for /status and admin).
type ProviderState struct {
	Name      string
	Breaker   string
	OpenUntil time.Time
	Polls     int
	Failures  int // total failed polls since start
	LastPoll  time.Time
	Interval  time.Duration
}

// CheckResult is the outcome of CheckNow for one watch.
type CheckResult struct {
	WatchID int64
	Params  Params
	Match   MatchResult
	Err     error // poll failed (Match is empty)
}

// ErrProviderPaused is returned by CheckNow while a provider's breaker is open.
var ErrProviderPaused = errors.New("provider paused after repeated failures — try again in a few minutes")

// Scheduler polls targets and evaluates watches.
type Scheduler struct {
	reg *Registry
	st  Store
	set Settings
	now func() time.Time

	mu            sync.Mutex
	rnd           *rand.Rand
	targets       map[tkey]*targetState
	limiters      map[string]*bucket
	breakers      map[string]*breaker
	stats         map[string]*ProviderState
	lastHeartbeat time.Time
	lastExpiryDay string
}

// NewScheduler builds a scheduler. now may be nil (time.Now).
func NewScheduler(reg *Registry, st Store, set Settings, now func() time.Time) *Scheduler {
	if now == nil {
		now = time.Now
	}
	s := &Scheduler{
		reg: reg, st: st, set: set, now: now,
		rnd:      rand.New(rand.NewSource(now().UnixNano())),
		targets:  map[tkey]*targetState{},
		limiters: map[string]*bucket{},
		breakers: map[string]*breaker{},
		stats:    map[string]*ProviderState{},
	}
	for _, n := range reg.Names() {
		s.limiters[n] = &bucket{}
		s.breakers[n] = &breaker{state: BreakerClosed}
		s.stats[n] = &ProviderState{Name: n}
	}
	return s
}

func logger() *slog.Logger { return platformlog.For("watch") }

// Run ticks until ctx ends.
func (s *Scheduler) Run(ctx context.Context) {
	logger().Info("scheduler started", "providers", strings.Join(s.reg.Names(), ","))
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	for {
		s.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Interval is the poll interval for a provider (setting <provider>.check_interval).
func (s *Scheduler) Interval(ctx context.Context, provider string) time.Duration {
	def, ok := defaultIntervals[provider]
	if !ok {
		def = defaultInterval
	}
	d := s.set.Duration(ctx, provider+".check_interval", def)
	if d < minInterval {
		d = minInterval
	}
	return d
}

func (s *Scheduler) rate(ctx context.Context, provider string) float64 {
	r := s.set.Float(ctx, provider+".max_rps", defaultMaxRPS)
	if r <= 0 {
		r = defaultMaxRPS
	}
	return r
}

type parsedWatch struct {
	Watch
	params Params
}

// group validates watches and groups them by target (unknown/disabled
// providers and bad params are skipped).
func (s *Scheduler) group(ws []Watch) map[tkey][]parsedWatch {
	out := map[tkey][]parsedWatch{}
	for _, w := range ws {
		prov, ok := s.reg.Get(w.Provider)
		if !ok {
			continue // provider disabled
		}
		p, err := prov.ValidateParams(w.Params)
		if err != nil {
			logger().Warn("skipping watch with bad params", "watch_id", w.ID, "err", err)
			continue
		}
		k := tkey{w.Provider, prov.TargetKey(p)}
		out[k] = append(out[k], parsedWatch{w, p})
	}
	return out
}

// Tick runs one scheduling round at s.now(): daily expiry, every due target
// polled once, heartbeats.
func (s *Scheduler) Tick(ctx context.Context) {
	now := s.now()
	s.expireIfNewDay(ctx, now)

	ws, err := s.st.ActiveWatches(ctx)
	if err != nil {
		logger().Error("load active watches", "err", err)
		return
	}
	groups := s.group(ws)

	keys := make([]tkey, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].provider != keys[j].provider {
			return keys[i].provider < keys[j].provider
		}
		return keys[i].target < keys[j].target
	})

	s.mu.Lock()
	for k := range s.targets { // forget targets nobody watches any more
		if _, ok := groups[k]; !ok {
			delete(s.targets, k)
		}
	}
	s.mu.Unlock()

	for _, k := range keys {
		if ctx.Err() != nil {
			return
		}
		if !s.claim(ctx, k, now) {
			continue
		}
		s.poll(ctx, k, groups[k], true)
	}
	s.heartbeatIfDue(ctx, now, groups)
}

// claim decides whether target k is polled now: due, breaker allows, and a
// rate-limit token is available.
func (s *Scheduler) claim(ctx context.Context, k tkey, now time.Time) bool {
	s.mu.Lock()
	st := s.targets[k]
	if st != nil && now.Before(st.nextDue) {
		s.mu.Unlock()
		return false
	}
	if !s.breakers[k.provider].allow(now) {
		s.mu.Unlock()
		return false
	}
	s.mu.Unlock()
	if !s.limiters[k.provider].take(now, s.rate(ctx, k.provider)) {
		s.mu.Lock()
		// Didn't get a token: undo a half-open trial so it's retried next tick.
		if b := s.breakers[k.provider]; b.state == BreakerHalfOpen {
			b.state = BreakerOpen
		}
		s.mu.Unlock()
		return false
	}
	return true
}

// poll fetches target k once and evaluates its watches; alert=false (CheckNow)
// updates results but sends nothing.
func (s *Scheduler) poll(ctx context.Context, k tkey, ws []parsedWatch, alert bool) map[int64]CheckResult {
	prov, _ := s.reg.Get(k.provider)
	start := s.now()
	pctx, cancel := context.WithTimeout(ctx, pollTimeout)
	obs, err := prov.Poll(pctx, k.target)
	cancel()
	end := s.now()

	run := PollRun{Provider: k.provider, TargetKey: k.target, StartedAt: start, Duration: end.Sub(start), OK: err == nil}
	if err != nil {
		run.Err = err.Error()
		var hs HTTPStatuser
		if errors.As(err, &hs) {
			run.HTTPStatus = hs.HTTPStatus()
		}
	} else {
		run.HTTPStatus = 200
	}
	if rerr := s.st.RecordPoll(ctx, run); rerr != nil {
		logger().Error("record poll", "err", rerr)
	}
	s.afterPoll(ctx, k, err == nil, end)
	logger().Info("poll", "provider", k.provider, "target", k.target, "ok", err == nil,
		"duration_ms", run.Duration.Milliseconds(), "watches", len(ws))

	results := map[int64]CheckResult{}
	if err != nil {
		logger().Warn("poll failed", "provider", k.provider, "target", k.target, "err", err)
		msg := i18n.M("watch.fetch_error", "error", err.Error())
		for _, w := range ws {
			s.saveResult(ctx, w.Watch, i18n.Render("en", msg), msg, w.Available)
			results[w.ID] = CheckResult{WatchID: w.ID, Params: w.params, Err: err}
		}
		return results
	}
	if obs.At.IsZero() {
		obs.At = end
	}
	s.recordSnapshots(ctx, k, obs)

	repeat := s.set.Duration(ctx, "alert_repeat", defaultAlertRepeat)
	r := renderer(prov)
	for _, w := range ws {
		m := prov.Match(w.params, obs)
		m.Summary = m.EnglishSummary()
		s.saveResult(ctx, w.Watch, m.Summary, m.Msg, m.Available)
		if alert {
			s.notifyMatch(ctx, r, w, m, end, repeat)
		}
		results[w.ID] = CheckResult{WatchID: w.ID, Params: w.params, Match: m}
	}
	return results
}

// afterPoll updates breaker, stats and the target's next due time.
func (s *Scheduler) afterPoll(ctx context.Context, k tkey, ok bool, now time.Time) {
	interval := s.Interval(ctx, k.provider)
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.targets[k]
	if st == nil {
		st = &targetState{}
		s.targets[k] = st
	}
	ps := s.stats[k.provider]
	ps.Polls++
	ps.LastPoll = now
	ps.Interval = interval
	if ok {
		st.failures = 0
		st.nextDue = now.Add(s.jitterLocked(interval))
	} else {
		st.failures++
		ps.Failures++
		st.nextDue = now.Add(backoff(interval, st.failures))
	}
	b := s.breakers[k.provider]
	if b.record(ok, now) {
		logger().Error("circuit breaker open: provider paused", "provider", k.provider,
			"consecutive_failures", b.failures, "until", b.openUntil)
	}
}

func (s *Scheduler) jitterLocked(d time.Duration) time.Duration {
	return time.Duration(float64(d) * (0.8 + 0.4*s.rnd.Float64()))
}

func (s *Scheduler) saveResult(ctx context.Context, w Watch, summary string, msg i18n.Msg, available bool) {
	if w.LastResult == summary && w.Available == available && w.LastResultMsg.Key == msg.Key {
		return
	}
	if err := s.st.UpdateResult(ctx, w.ID, summary, msg, available); err != nil {
		logger().Error("update result", "watch_id", w.ID, "err", err)
	}
}

// notifyMatch queues an alert when the watch became available or alert_repeat
// passed since the last one, and the one-time warning.
func (s *Scheduler) notifyMatch(ctx context.Context, r Renderer, w parsedWatch, m MatchResult, now time.Time, repeat time.Duration) {
	id := w.ID
	if m.Available && !w.Muted &&
		(!w.Available || w.LastAlertAt == nil || now.Sub(*w.LastAlertAt) >= repeat) {
		s.notify(ctx, Notification{UserID: w.UserID, WatchID: &id, Kind: KindAlert,
			Msg: r.AlertMsg(id, w.params, m), Link: m.Link, LinkHint: m.LinkHint})
		if err := s.st.SetLastAlert(ctx, id, now); err != nil {
			logger().Error("set last alert", "watch_id", id, "err", err)
		}
	}
	switch {
	case m.Warning.Key != "" && !w.Warned && !w.Muted:
		s.notify(ctx, Notification{UserID: w.UserID, WatchID: &id, Kind: KindSystem,
			Msg: r.WarningMsg(id, w.params, m)})
		_ = s.st.SetWarned(ctx, id, true)
	case m.Warning.Key == "" && w.Warned:
		_ = s.st.SetWarned(ctx, id, false)
	}
}

func (s *Scheduler) notify(ctx context.Context, n Notification) {
	if err := s.st.Notify(ctx, n); err != nil {
		logger().Error("queue notification", "kind", n.Kind, "err", err)
	}
}

// recordSnapshots inserts only (train, class) rows whose free seats changed
// since the latest snapshot; a class that vanished from the response is
// recorded as 0 once.
func (s *Scheduler) recordSnapshots(ctx context.Context, k tkey, obs Observation) {
	latest, err := s.st.LatestSnapshots(ctx, k.provider, k.target)
	if err != nil {
		logger().Error("latest snapshots", "err", err)
		return
	}
	var changed []SeatItem
	seen := map[SnapKey]bool{}
	for _, it := range obs.Items {
		key := SnapKey{it.TrainNo, it.Class}
		seen[key] = true
		if prev, ok := latest[key]; !ok || prev != it.Free {
			changed = append(changed, it)
		}
	}
	for key, prev := range latest {
		if !seen[key] && prev != 0 {
			changed = append(changed, SeatItem{TrainNo: key.TrainNo, Class: key.Class, Free: 0})
		}
	}
	if len(changed) == 0 {
		return
	}
	sort.Slice(changed, func(i, j int) bool {
		if changed[i].TrainNo != changed[j].TrainNo {
			return changed[i].TrainNo < changed[j].TrainNo
		}
		return changed[i].Class < changed[j].Class
	})
	if err := s.st.InsertSnapshots(ctx, k.provider, k.target, obs.At, changed); err != nil {
		logger().Error("insert snapshots", "err", err)
	}
}

// heartbeatIfDue queues one summary per user every heartbeat_every (0 = off),
// skipping watches whose heartbeat is off.
func (s *Scheduler) heartbeatIfDue(ctx context.Context, now time.Time, groups map[tkey][]parsedWatch) {
	every := s.set.Duration(ctx, "heartbeat_every", 0)
	if every <= 0 {
		return
	}
	s.mu.Lock()
	if s.lastHeartbeat.IsZero() {
		s.lastHeartbeat = now // first one a full period after start
	}
	if now.Sub(s.lastHeartbeat) < every {
		s.mu.Unlock()
		return
	}
	s.lastHeartbeat = now
	s.mu.Unlock()

	type line struct {
		label  string
		result i18n.Msg
	}
	byUser := map[int64][]line{}
	for k, ws := range groups {
		prov, _ := s.reg.Get(k.provider)
		r := renderer(prov)
		for _, w := range ws {
			if w.HeartbeatOff {
				continue
			}
			res := w.LastResultMsg
			if res.Key == "" {
				res = i18n.M("not_checked")
			}
			byUser[w.UserID] = append(byUser[w.UserID], line{r.Label(w.ID, w.params), res})
		}
	}
	for uid, ls := range byUser {
		sort.Slice(ls, func(i, j int) bool { return ls[i].label < ls[j].label })
		msgs := make([]i18n.Msg, len(ls))
		for i, l := range ls {
			msgs[i] = i18n.M("heartbeat.line", "label", l.label, "result", l.result)
		}
		s.notify(ctx, Notification{UserID: uid, Kind: KindHeartbeat, Msg: i18n.M("heartbeat", "n", len(ls), "lines", msgs)})
	}
}

// expireIfNewDay expires watches dated before today (Tbilisi) once per day.
func (s *Scheduler) expireIfNewDay(ctx context.Context, now time.Time) {
	day := now.In(tbilisi).Format("2006-01-02")
	s.mu.Lock()
	if day == s.lastExpiryDay {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	d, _ := time.Parse("2006-01-02", day)
	expired, err := s.st.ExpireBefore(ctx, d)
	if err != nil {
		logger().Error("expire watches", "err", err)
		return // retried next tick
	}
	s.mu.Lock()
	s.lastExpiryDay = day
	s.mu.Unlock()
	for _, w := range expired {
		prov, ok := s.reg.Get(w.Provider)
		if !ok {
			continue
		}
		p, err := prov.ValidateParams(w.Params)
		if err != nil {
			continue
		}
		id := w.ID
		s.notify(ctx, Notification{UserID: w.UserID, WatchID: &id, Kind: KindSystem,
			Msg: renderer(prov).ExpiredMsg(id, p)})
	}
	if len(expired) > 0 {
		logger().Info("expired watches", "count", len(expired), "before", day)
	}
}

// CheckNow polls the targets of the given watches right away (one request per
// target, still rate-limited) and returns each watch's fresh result. It does
// not send alerts; the next scheduled poll does.
func (s *Scheduler) CheckNow(ctx context.Context, ids ...int64) (map[int64]CheckResult, error) {
	groups := map[tkey][]parsedWatch{}
	for _, id := range ids {
		w, err := s.st.WatchByID(ctx, id)
		if err != nil {
			return nil, err
		}
		for k, pw := range s.group([]Watch{w}) {
			groups[k] = append(groups[k], pw...)
		}
	}
	out := map[int64]CheckResult{}
	for k, ws := range groups {
		s.mu.Lock()
		b := s.breakers[k.provider]
		paused := b.state == BreakerOpen && s.now().Before(b.openUntil)
		s.mu.Unlock()
		if paused {
			for _, w := range ws {
				out[w.ID] = CheckResult{WatchID: w.ID, Params: w.params, Err: ErrProviderPaused}
			}
			continue
		}
		if err := s.limiters[k.provider].wait(ctx, s.rate(ctx, k.provider)); err != nil {
			return out, err
		}
		for id, r := range s.poll(ctx, k, ws, false) {
			out[id] = r
		}
	}
	return out, nil
}

// States reports each provider's runtime state.
func (s *Scheduler) States() []ProviderState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ProviderState, 0, len(s.stats))
	for _, n := range s.reg.Names() {
		ps := *s.stats[n]
		b := s.breakers[n]
		ps.Breaker, ps.OpenUntil = b.state, b.openUntil
		out = append(out, ps)
	}
	return out
}

// State reports one provider's runtime state.
func (s *Scheduler) State(provider string) (ProviderState, bool) {
	for _, ps := range s.States() {
		if ps.Name == provider {
			return ps, true
		}
	}
	return ProviderState{}, false
}
