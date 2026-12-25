package nike

// Persistence for the Nike parser. A chat's Nike subscription is a `watches`
// row (provider "nike") for the configured product, so it uses the same table
// the generic watch framework (T04) will run on:
//
//	watches.params     = {"group_key":"GbnAW5Hb","style_color":"IF2857-600","sizes":"10,10.5"}
//	watches.target_key = "<group_key>/<style_color>"
//	watches.muted      = /nike_stop
//
// The product itself still comes from env (one product for everyone); params
// record what the chat subscribed to.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	cfgpkg "jarvis-bot/internal/platform/config"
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
	// Targets lists subscribed, unmuted chats.
	Targets(ctx context.Context) ([]string, error)
}

// DBStore is the Postgres-backed Store.
type DBStore struct {
	users   *store.Users
	watches *store.Watches
	params  json.RawMessage
	target  string
}

var _ Store = (*DBStore)(nil)

// NewDBStore returns a Store whose new watches record the product in c.
func NewDBStore(c cfgpkg.Nike, users *store.Users, watches *store.Watches) *DBStore {
	p, _ := json.Marshal(map[string]string{
		"group_key": c.GroupKey, "style_color": c.StyleColor, "sizes": c.TargetSizesRaw,
	})
	return &DBStore{users: users, watches: watches, params: p, target: c.GroupKey + "/" + c.StyleColor}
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

func (d *DBStore) Targets(ctx context.Context) ([]string, error) {
	ws, err := d.watches.ListActive(ctx, name)
	if err != nil {
		return nil, err
	}
	seen := map[int64]bool{}
	var out []string
	for _, w := range ws {
		if w.Muted || seen[w.TelegramID] {
			continue
		}
		seen[w.TelegramID] = true
		out = append(out, strconv.FormatInt(w.TelegramID, 10))
	}
	return out, nil
}
