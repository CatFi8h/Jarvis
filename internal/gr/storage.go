package gr

// Persistence for the GR parser. The Watcher talks to a Store interface (so
// tests use an in-memory fake); production uses DBStore, which maps a Search
// to a `watches` row and the chat-level preferences to `users` columns:
//
//	watches.provider   = "gr"
//	watches.params     = {"from":"56014","to":"57151","date":"2027-01-15","dep_time":"07:45","train_no":"803"}
//	watches.target_key = "56014-57151-2027-01-15"   (one ticket-search request)
//	watches.expires_on = date
//	users.gr_subscribed / gr_muted / gr_heartbeat_off = the old per-chat Prefs
//
// Chats are addressed by their id string, which is the Telegram id
// (users.telegram_id).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"jarvis-bot/internal/i18n"
	grprov "jarvis-bot/internal/providers/gr"
	"jarvis-bot/internal/store"
)

// Search is one chat's watch for a specific train (route + date + time and/or
// number). A chat can run several searches concurrently.
type Search struct {
	ID       int64
	ChatID   string
	FromCode string
	ToCode   string
	Date     string // YYYY-MM-DD
	DepTime  string // HH:MM, normalized
	TrainNum string // e.g. "803"

	CreatedAt     time.Time
	LastAlert     time.Time
	Warned        bool     // one-time "train not found" warning sent
	LastResult    string   // English text (admin/logs)
	LastResultMsg i18n.Msg // translatable; Key empty for rows written before T05
	Available     bool
}

// Prefs are a chat's GR preferences.
type Prefs struct {
	Subscribed   bool
	Muted        bool // seat alerts paused (/gr_stop)
	HeartbeatOff bool // periodic summary off
}

// Store is what the commands need from persistence. Every chat-scoped method
// only sees that chat's searches. Poll results, alerts and expiry are the watch
// scheduler's business (internal/watch).
type Store interface {
	AddSearch(ctx context.Context, s Search) (Search, error)
	// CancelSearch cancels one of the chat's active searches (ok=false if
	// there is no such search for this chat).
	CancelSearch(ctx context.Context, chatID string, id int64) (s Search, ok bool, err error)
	CancelAllSearches(ctx context.Context, chatID string) (int, error)
	ChatSearches(ctx context.Context, chatID string) ([]Search, error)

	Prefs(ctx context.Context, chatID string) (Prefs, error)
	Subscribe(ctx context.Context, chatID string) error
	SetMuted(ctx context.Context, chatID string, muted bool) error
	SetHeartbeatOff(ctx context.Context, chatID string, off bool) error
}

// lastResultMsg decodes watches.last_result_key/args.
func lastResultMsg(w store.Watch) i18n.Msg {
	if w.LastResultKey == nil {
		return i18n.Msg{}
	}
	m := i18n.Msg{Key: *w.LastResultKey}
	if len(w.LastResultArgs) > 0 {
		_ = json.Unmarshal(w.LastResultArgs, &m.Args)
	}
	return m
}

// resultText renders the latest result in lang ("not checked yet" if none).
func (s *Search) resultText(lang string) string {
	switch {
	case s.LastResultMsg.Key != "":
		return i18n.Render(lang, s.LastResultMsg)
	case s.LastResult != "":
		return s.LastResult
	}
	return i18n.T(lang, "not_checked")
}

// ParamsOf returns the watches.params JSON for s.
func ParamsOf(s Search) json.RawMessage {
	b, _ := json.Marshal(grprov.Params{From: s.FromCode, To: s.ToCode, Date: s.Date, DepTime: s.DepTime, TrainNo: s.TrainNum})
	return b
}

// TargetKey is the dedup key of a search (see the provider).
func TargetKey(from, to, date string) string { return grprov.TargetKey(from, to, date) }

// targetShort describes what the search matches on, e.g. "N803 @ 08:00".
func (s *Search) targetShort() string {
	p := grprov.Params{DepTime: s.DepTime, TrainNo: s.TrainNum}
	return p.Target()
}

// label is "#12 Tbilisi→Batumi 2027-01-15 N803 @ 08:00".
func (s *Search) label() string {
	p := grprov.Params{From: s.FromCode, To: s.ToCode, Date: s.Date, DepTime: s.DepTime, TrainNo: s.TrainNum}
	return p.Label(s.ID)
}

// DBStore is the Postgres-backed Store.
type DBStore struct {
	users   *store.Users
	watches *store.Watches
	quota   Quota
}

// Quota checks plan limits before a watch is created (auth.Quotas).
type Quota interface {
	CheckNewWatch(ctx context.Context, userID int64, plan string) error
}

// NewDBStore returns a Store over the users and watches repositories; quota
// may be nil (no limit, tests).
func NewDBStore(users *store.Users, watches *store.Watches, quota Quota) *DBStore {
	return &DBStore{users: users, watches: watches, quota: quota}
}

var _ Store = (*DBStore)(nil)

// ParseChatID converts a chat id string to the Telegram id.
func ParseChatID(chatID string) (int64, error) {
	id, err := strconv.ParseInt(chatID, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("bad chat id %q", chatID)
	}
	return id, nil
}

// user resolves a chat to its users row, creating it if needed (a Mini App
// user may never have sent a command).
func (d *DBStore) user(ctx context.Context, chatID string) (store.User, error) {
	tgID, err := ParseChatID(chatID)
	if err != nil {
		return store.User{}, err
	}
	return d.users.Ensure(ctx, tgID)
}

// ParseDay parses a YYYY-MM-DD date as a UTC midnight (how pgx returns `date`).
func ParseDay(date string) (time.Time, error) {
	return time.Parse("2006-01-02", date)
}

// SearchFromWatch maps a watches row back to a Search.
func SearchFromWatch(w store.Watch) (Search, error) {
	var p grprov.Params
	if err := json.Unmarshal(w.Params, &p); err != nil {
		return Search{}, fmt.Errorf("watch %d: bad params: %w", w.ID, err)
	}
	s := Search{
		ID:            w.ID,
		ChatID:        strconv.FormatInt(w.TelegramID, 10),
		FromCode:      p.From,
		ToCode:        p.To,
		Date:          p.Date,
		DepTime:       p.DepTime,
		TrainNum:      p.TrainNo,
		CreatedAt:     w.CreatedAt,
		Warned:        w.WarnedNotFound,
		LastResult:    w.LastResultText(),
		LastResultMsg: lastResultMsg(w),
		Available:     w.Available,
	}
	if w.LastAlertAt != nil {
		s.LastAlert = *w.LastAlertAt
	}
	return s, nil
}

func searches(ws []store.Watch) ([]Search, error) {
	out := make([]Search, 0, len(ws))
	for _, w := range ws {
		s, err := SearchFromWatch(w)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func (d *DBStore) AddSearch(ctx context.Context, s Search) (Search, error) {
	u, err := d.user(ctx, s.ChatID)
	if err != nil {
		return Search{}, err
	}
	if d.quota != nil {
		if err := d.quota.CheckNewWatch(ctx, u.ID, u.Plan); err != nil {
			return Search{}, err
		}
	}
	day, err := ParseDay(s.Date)
	if err != nil {
		return Search{}, err
	}
	w, err := d.watches.Create(ctx, store.NewWatch{
		UserID: u.ID, Provider: name, Params: ParamsOf(s),
		TargetKey: TargetKey(s.FromCode, s.ToCode, s.Date), ExpiresOn: &day,
	})
	if err != nil {
		return Search{}, err
	}
	return SearchFromWatch(w)
}

func (d *DBStore) CancelSearch(ctx context.Context, chatID string, id int64) (Search, bool, error) {
	u, err := d.user(ctx, chatID)
	if err != nil {
		return Search{}, false, err
	}
	w, err := d.watches.Get(ctx, u.ID, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (w.Status != store.StatusActive || w.Provider != name)) {
		return Search{}, false, nil
	}
	if err != nil {
		return Search{}, false, err
	}
	ok, err := d.watches.Cancel(ctx, u.ID, id)
	if err != nil || !ok {
		return Search{}, false, err
	}
	s, err := SearchFromWatch(w)
	return s, err == nil, err
}

func (d *DBStore) CancelAllSearches(ctx context.Context, chatID string) (int, error) {
	u, err := d.user(ctx, chatID)
	if err != nil {
		return 0, err
	}
	return d.watches.CancelAll(ctx, u.ID, name)
}

func (d *DBStore) ChatSearches(ctx context.Context, chatID string) ([]Search, error) {
	tgID, err := ParseChatID(chatID)
	if err != nil {
		return nil, err
	}
	u, err := d.users.ByTelegramID(ctx, tgID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil // never seen this chat: no searches
	} else if err != nil {
		return nil, err
	}
	ws, err := d.watches.ListActiveByUser(ctx, u.ID, name)
	if err != nil {
		return nil, err
	}
	return searches(ws)
}

func (d *DBStore) Prefs(ctx context.Context, chatID string) (Prefs, error) {
	tgID, err := ParseChatID(chatID)
	if err != nil {
		return Prefs{}, err
	}
	u, err := d.users.ByTelegramID(ctx, tgID)
	if errors.Is(err, store.ErrNotFound) {
		return Prefs{}, nil
	} else if err != nil {
		return Prefs{}, err
	}
	return Prefs{Subscribed: u.GrSubscribed, Muted: u.GrMuted, HeartbeatOff: u.GrHeartbeatOff}, nil
}

func (d *DBStore) Subscribe(ctx context.Context, chatID string) error {
	u, err := d.user(ctx, chatID)
	if err != nil {
		return err
	}
	return d.users.SetGRSubscribed(ctx, u.ID)
}

func (d *DBStore) SetMuted(ctx context.Context, chatID string, muted bool) error {
	u, err := d.user(ctx, chatID)
	if err != nil {
		return err
	}
	return d.users.SetGRMuted(ctx, u.ID, muted)
}

func (d *DBStore) SetHeartbeatOff(ctx context.Context, chatID string, off bool) error {
	u, err := d.user(ctx, chatID)
	if err != nil {
		return err
	}
	return d.users.SetGRHeartbeatOff(ctx, u.ID, off)
}
