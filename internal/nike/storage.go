package nike

// Persistence for the Nike parser. A chat's Nike subscription is a `watches`
// row (provider "nike") for the configured product, so it uses the same table
// the generic watch framework (T04) will run on:
//
//	watches.params     = {"group_key":"GbnAW5Hb","style_color":"IF2857-600","sizes":["10","10.5"],
//	                      "marketplace":"US","language":"en"}
//	watches.target_key = "<group_key>/<style_color>/<marketplace>/<language>"
//	watches.muted      = /nike_stop
//
// The product itself still comes from env (one product for everyone); params
// record what the chat subscribed to.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"

	"jarvis-bot/internal/i18n"
	cfgpkg "jarvis-bot/internal/platform/config"
	nikeprov "jarvis-bot/internal/providers/nike"
	"jarvis-bot/internal/store"
)

// Prefs is a chat's Nike subscription state.
type Prefs struct {
	Subscribed bool
	Muted      bool
}

// Store is what the Monitor needs from persistence.
type Store interface {
	// Subscribe opts the chat in (creating its watch if needed) and unmutes.
	Subscribe(ctx context.Context, chatID string) error
	SetMuted(ctx context.Context, chatID string, muted bool) error
	Prefs(ctx context.Context, chatID string) (Prefs, error)
	// Watch returns the chat's active nike watch (ok=false if not subscribed).
	Watch(ctx context.Context, chatID string) (w ChatWatch, ok bool, err error)
}

// ChatWatch is the part of a chat's nike watch the commands show.
type ChatWatch struct {
	ID         int64
	LastResult string   // English
	ResultMsg  i18n.Msg // translatable (Key empty if not polled yet)
}

// SizesOf turns TARGET_SIZES into the params list (nil/empty = all).
func SizesOf(c cfgpkg.Nike) []string {
	if c.TargetSizes == nil {
		return nil
	}
	out := make([]string, 0, len(c.TargetSizes))
	for s := range c.TargetSizes {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return sizeLess(out[i], out[j]) })
	return out
}

// sizeLess sorts numeric labels numerically ("9.5" < "10").
func sizeLess(a, b string) bool {
	var fa, fb float64
	_, errA := fmt.Sscanf(a, "%f", &fa)
	_, errB := fmt.Sscanf(b, "%f", &fb)
	if errA == nil && errB == nil {
		return fa < fb
	}
	return a < b
}

// DBStore is the Postgres-backed Store.
type DBStore struct {
	users   *store.Users
	watches *store.Watches
	quota   Quota
	params  json.RawMessage
	target  string
}

// Quota checks plan limits before a watch is created (auth.Quotas).
type Quota interface {
	CheckNewWatch(ctx context.Context, userID int64, plan string) error
}

var _ Store = (*DBStore)(nil)

// NewDBStore returns a Store whose new watches record the product in c.
func NewDBStore(c cfgpkg.Nike, users *store.Users, watches *store.Watches, quota Quota) *DBStore {
	pr := nikeprov.Params{GroupKey: c.GroupKey, StyleColor: c.StyleColor, Sizes: SizesOf(c),
		Marketplace: c.Marketplace, Language: c.Language}
	p, _ := json.Marshal(pr)
	target := nikeprov.New().TargetKey(&pr)
	return &DBStore{users: users, watches: watches, quota: quota, params: p, target: target}
}

func (d *DBStore) userID(ctx context.Context, chatID string, create bool) (int64, bool, error) {
	tgID, err := strconv.ParseInt(chatID, 10, 64)
	if err != nil {
		return 0, false, fmt.Errorf("bad chat id %q", chatID)
	}
	if create {
		u, err := d.users.Ensure(ctx, tgID)
		return u.ID, err == nil, err
	}
	u, err := d.users.ByTelegramID(ctx, tgID)
	if errors.Is(err, store.ErrNotFound) {
		return 0, false, nil
	}
	return u.ID, err == nil, err
}

func (d *DBStore) Subscribe(ctx context.Context, chatID string) error {
	uid, _, err := d.userID(ctx, chatID, true)
	if err != nil {
		return err
	}
	ws, err := d.watches.ListActiveByUser(ctx, uid, name)
	if err != nil {
		return err
	}
	if len(ws) == 0 {
		if d.quota != nil {
			u, err := d.users.ByID(ctx, uid)
			if err != nil {
				return err
			}
			if err := d.quota.CheckNewWatch(ctx, uid, u.Plan); err != nil {
				return err
			}
		}
		_, err = d.watches.Create(ctx, store.NewWatch{UserID: uid, Provider: name, Params: d.params, TargetKey: d.target})
		return err
	}
	return d.setMuted(ctx, uid, ws, false)
}

func (d *DBStore) setMuted(ctx context.Context, uid int64, ws []store.Watch, muted bool) error {
	for _, w := range ws {
		if _, err := d.watches.SetMuted(ctx, uid, w.ID, muted); err != nil {
			return err
		}
	}
	return nil
}

func (d *DBStore) SetMuted(ctx context.Context, chatID string, muted bool) error {
	uid, ok, err := d.userID(ctx, chatID, false)
	if err != nil || !ok {
		return err // unknown chat: nothing to mute
	}
	ws, err := d.watches.ListActiveByUser(ctx, uid, name)
	if err != nil {
		return err
	}
	return d.setMuted(ctx, uid, ws, muted)
}

func (d *DBStore) Prefs(ctx context.Context, chatID string) (Prefs, error) {
	uid, ok, err := d.userID(ctx, chatID, false)
	if err != nil || !ok {
		return Prefs{}, err
	}
	ws, err := d.watches.ListActiveByUser(ctx, uid, name)
	if err != nil || len(ws) == 0 {
		return Prefs{}, err
	}
	return Prefs{Subscribed: true, Muted: ws[0].Muted}, nil
}

func (d *DBStore) Watch(ctx context.Context, chatID string) (ChatWatch, bool, error) {
	uid, ok, err := d.userID(ctx, chatID, false)
	if err != nil || !ok {
		return ChatWatch{}, false, err
	}
	ws, err := d.watches.ListActiveByUser(ctx, uid, name)
	if err != nil || len(ws) == 0 {
		return ChatWatch{}, false, err
	}
	cw := ChatWatch{ID: ws[0].ID, LastResult: ws[0].LastResultText()}
	if k := ws[0].LastResultKey; k != nil {
		cw.ResultMsg.Key = *k
		_ = json.Unmarshal(ws[0].LastResultArgs, &cw.ResultMsg.Args)
	}
	return cw, true, nil
}
