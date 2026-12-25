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

	CreatedAt  time.Time
	LastAlert  time.Time
	Warned     bool // one-time "train not found" warning sent
	LastResult string
	Available  bool
}

// routeKey groups searches that can share one API request.
func (s *Search) routeKey() routeKey {
	return routeKey{From: s.FromCode, To: s.ToCode, Date: s.Date}
}

type routeKey struct {
	From, To, Date string
}

// Prefs are a chat's GR preferences.
type Prefs struct {
	Subscribed   bool
	Muted        bool // seat alerts paused (/gr_stop)
	HeartbeatOff bool // periodic summary off
}

// Store is what the Watcher needs from persistence. Every chat-scoped method
// only sees that chat's searches.
type Store interface {
	AddSearch(ctx context.Context, s Search) (Search, error)
	// CancelSearch cancels one of the chat's active searches (ok=false if
	// there is no such search for this chat).
	CancelSearch(ctx context.Context, chatID string, id int64) (s Search, ok bool, err error)
	CancelAllSearches(ctx context.Context, chatID string) (int, error)
	// ExpireBefore ends searches dated before date (YYYY-MM-DD) and returns
	// them so their chats can be told.
	ExpireBefore(ctx context.Context, date string) ([]Search, error)
	ActiveSearches(ctx context.Context) ([]Search, error)
	ChatSearches(ctx context.Context, chatID string) ([]Search, error)
	SetResult(ctx context.Context, id int64, lastResult string, available bool) error
	SetLastAlert(ctx context.Context, id int64, at time.Time) error
	SetWarned(ctx context.Context, id int64, warned bool) error

	Prefs(ctx context.Context, chatID string) (Prefs, error)
	Subscribe(ctx context.Context, chatID string) error
	SetMuted(ctx context.Context, chatID string, muted bool) error
	SetHeartbeatOff(ctx context.Context, chatID string, off bool) error
	// Targets lists subscribed chats that want alerts (wantAlert) or
	// heartbeats (!wantAlert).
	Targets(ctx context.Context, wantAlert bool) ([]string, error)
}

// WatchParams is the JSON stored in watches.params for a GR search.
type WatchParams struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Date    string `json:"date"`
	DepTime string `json:"dep_time,omitempty"`
	TrainNo string `json:"train_no,omitempty"`
}

// ParamsOf returns the watches.params JSON for s.
func ParamsOf(s Search) json.RawMessage {
	b, _ := json.Marshal(WatchParams{From: s.FromCode, To: s.ToCode, Date: s.Date, DepTime: s.DepTime, TrainNo: s.TrainNum})
	return b
}

// TargetKey is the dedup key of a search: one ticket-search request serves
// every search with the same key.
func TargetKey(from, to, date string) string { return from + "-" + to + "-" + date }

// DBStore is the Postgres-backed Store.
type DBStore struct {
	users   *store.Users
	watches *store.Watches
}

// NewDBStore returns a Store over the users and watches repositories.
func NewDBStore(users *store.Users, watches *store.Watches) *DBStore {
	return &DBStore{users: users, watches: watches}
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
	var p WatchParams
	if err := json.Unmarshal(w.Params, &p); err != nil {
		return Search{}, fmt.Errorf("watch %d: bad params: %w", w.ID, err)
	}
	s := Search{
		ID:         w.ID,
		ChatID:     strconv.FormatInt(w.TelegramID, 10),
		FromCode:   p.From,
		ToCode:     p.To,
		Date:       p.Date,
		DepTime:    p.DepTime,
		TrainNum:   p.TrainNo,
		CreatedAt:  w.CreatedAt,
		Warned:     w.WarnedNotFound,
		LastResult: w.LastResultText(),
		Available:  w.Available,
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

func (d *DBStore) ExpireBefore(ctx context.Context, date string) ([]Search, error) {
	day, err := ParseDay(date)
	if err != nil {
		return nil, err
	}
	ws, err := d.watches.ExpireBefore(ctx, day)
	if err != nil {
		return nil, err
	}
	// ExpireBefore covers every provider; only report our own.
	mine := ws[:0]
	for _, w := range ws {
		if w.Provider == name {
			mine = append(mine, w)
		}
	}
	return searches(mine)
}

func (d *DBStore) ActiveSearches(ctx context.Context) ([]Search, error) {
	ws, err := d.watches.ListActive(ctx, name)
	if err != nil {
		return nil, err
	}
	return searches(ws)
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

func (d *DBStore) SetResult(ctx context.Context, id int64, lastResult string, available bool) error {
	return d.watches.UpdateResult(ctx, id, lastResult, available)
}

func (d *DBStore) SetLastAlert(ctx context.Context, id int64, at time.Time) error {
	return d.watches.SetLastAlert(ctx, id, at)
}

func (d *DBStore) SetWarned(ctx context.Context, id int64, warned bool) error {
	return d.watches.SetWarned(ctx, id, warned)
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

func (d *DBStore) Targets(ctx context.Context, wantAlert bool) ([]string, error) {
	ids, err := d.users.GRTargets(ctx, wantAlert)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, strconv.FormatInt(id, 10))
	}
	return out, nil
}
