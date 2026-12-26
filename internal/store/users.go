package store

import (
	"context"
	"fmt"
	"time"

	"jarvis-bot/internal/store/storedb"
)

// User is a users row. Identity is the Telegram id (== private chat id).
type User = storedb.User

// Langs are the UI/bot languages; anything else falls back to English.
var Langs = map[string]bool{"en": true, "ru": true, "ka": true}

// NormalizeLang maps a Telegram language_code ("ru", "ru-RU", "pt-br") to a
// supported language, defaulting to "en".
func NormalizeLang(code string) string {
	if len(code) >= 2 && Langs[code[:2]] {
		return code[:2]
	}
	return "en"
}

// Roles.
const (
	RoleUser  = "user"
	RoleAdmin = "admin"
)

// Users is the users repository.
type Users struct {
	q      *storedb.Queries
	admins map[int64]bool // ADMIN_TELEGRAM_IDS: promoted to admin on upsert
	audit  *Audit
}

// NewUsers returns a Users repository over db.
func NewUsers(db DBTX) *Users { return &Users{q: storedb.New(db), audit: NewAudit(db)} }

// WithAdmins makes UpsertFromTelegram/Ensure promote these Telegram ids to
// admin (bootstrap from ADMIN_TELEGRAM_IDS). Removing an id from the list
// doesn't demote: that's an explicit admin action.
func (u *Users) WithAdmins(tgIDs []int64) *Users {
	u.admins = map[int64]bool{}
	for _, id := range tgIDs {
		u.admins[id] = true
	}
	return u
}

func (u *Users) promote(ctx context.Context, usr User) (User, error) {
	if !u.admins[usr.TelegramID] || usr.Role == RoleAdmin {
		return usr, nil
	}
	if err := u.q.SetUserRole(ctx, storedb.SetUserRoleParams{ID: usr.ID, Role: RoleAdmin}); err != nil {
		return usr, fmt.Errorf("promote admin: %w", err)
	}
	_ = u.audit.Log(ctx, nil, "user.promote_admin", fmt.Sprintf("user:%d", usr.ID), map[string]any{"source": "ADMIN_TELEGRAM_IDS"})
	usr.Role = RoleAdmin
	return usr, nil
}

// UpsertFromTelegram creates the user on first contact or refreshes their
// Telegram profile (username, first name) and last_seen_at. lang is only used
// when the row is created, so a language the user picks later isn't
// overwritten by their Telegram client's locale.
func (u *Users) UpsertFromTelegram(ctx context.Context, tgID int64, username, firstName, lang string) (User, error) {
	usr, err := u.q.UpsertUser(ctx, storedb.UpsertUserParams{
		TelegramID: tgID,
		Username:   nilIfEmpty(username),
		FirstName:  nilIfEmpty(firstName),
		Lang:       NormalizeLang(lang),
	})
	if err != nil {
		return User{}, fmt.Errorf("upsert user %d: %w", tgID, err)
	}
	u.markActive(ctx, usr.ID)
	return u.promote(ctx, usr)
}

// markActive records today's activity for the DAU chart. Best effort: a
// failure here must not fail the request that touched the user.
func (u *Users) markActive(ctx context.Context, id int64) {
	_ = u.q.MarkActiveDay(ctx, storedb.MarkActiveDayParams{Day: BusinessDay(time.Now()), UserID: id})
}

// Ensure returns the user for tgID, creating a bare row if needed.
func (u *Users) Ensure(ctx context.Context, tgID int64) (User, error) {
	usr, err := u.q.EnsureUser(ctx, tgID)
	if err != nil {
		return User{}, fmt.Errorf("ensure user %d: %w", tgID, err)
	}
	return u.promote(ctx, usr)
}

// Ban blocks a user from the API (and is audited). actor nil = system.
func (u *Users) Ban(ctx context.Context, actor *int64, id int64, reason string) error {
	if err := u.q.BanUser(ctx, id); err != nil {
		return fmt.Errorf("ban user: %w", err)
	}
	return u.audit.Log(ctx, actor, "user.ban", fmt.Sprintf("user:%d", id), map[string]any{"reason": reason})
}

// Unban lifts a ban (audited).
func (u *Users) Unban(ctx context.Context, actor *int64, id int64) error {
	if err := u.q.UnbanUser(ctx, id); err != nil {
		return fmt.Errorf("unban user: %w", err)
	}
	return u.audit.Log(ctx, actor, "user.unban", fmt.Sprintf("user:%d", id), nil)
}

// ByID returns a user by internal id.
func (u *Users) ByID(ctx context.Context, id int64) (User, error) {
	usr, err := u.q.GetUserByID(ctx, id)
	return usr, notFound(err)
}

// ByTelegramID returns a user by Telegram id.
func (u *Users) ByTelegramID(ctx context.Context, tgID int64) (User, error) {
	usr, err := u.q.GetUserByTelegramID(ctx, tgID)
	return usr, notFound(err)
}

// SetLang sets the user's language (en, ru or ka).
func (u *Users) SetLang(ctx context.Context, id int64, lang string) error {
	if !Langs[lang] {
		return fmt.Errorf("unsupported language %q", lang)
	}
	return u.q.SetUserLang(ctx, storedb.SetUserLangParams{ID: id, Lang: lang})
}

// TouchLastSeen records activity.
func (u *Users) TouchLastSeen(ctx context.Context, id int64) error {
	u.markActive(ctx, id)
	return u.q.TouchLastSeen(ctx, id)
}

// MarkBlockedBot records that Telegram said the user blocked the bot.
func (u *Users) MarkBlockedBot(ctx context.Context, id int64) error {
	return u.q.MarkBlockedBot(ctx, id)
}

// Unblock clears blocked_bot_at and resumes the watches paused when the user
// blocked the bot (they wrote to us again, so they unblocked it).
func (u *Users) Unblock(ctx context.Context, id int64) error {
	if err := u.q.ClearBlockedBot(ctx, id); err != nil {
		return err
	}
	_, err := u.q.ResumeUserWatches(ctx, id)
	return err
}

// SetGRSubscribed opts the user in to GR and unmutes alerts.
func (u *Users) SetGRSubscribed(ctx context.Context, id int64) error {
	return u.q.SetGRSubscribed(ctx, id)
}

// SetGRMuted pauses or resumes GR seat alerts for the user.
func (u *Users) SetGRMuted(ctx context.Context, id int64, muted bool) error {
	return u.q.SetGRMuted(ctx, storedb.SetGRMutedParams{ID: id, Muted: muted})
}

// SetGRHeartbeatOff silences or restores the periodic GR summary.
func (u *Users) SetGRHeartbeatOff(ctx context.Context, id int64, off bool) error {
	return u.q.SetGRHeartbeatOff(ctx, storedb.SetGRHeartbeatOffParams{ID: id, HeartbeatOff: off})
}

// GRTargets returns the Telegram ids that should get a GR broadcast:
// subscribed and not muted (alerts) or not silenced (heartbeats).
func (u *Users) GRTargets(ctx context.Context, wantAlert bool) ([]int64, error) {
	return u.q.ListGRTargets(ctx, wantAlert)
}

// ImportLegacy inserts a user from the JSON registry; ok=false means the
// Telegram id already existed and nothing was changed.
func (u *Users) ImportLegacy(ctx context.Context, tgID int64, subscribed, muted, heartbeatOff bool) (User, bool, error) {
	usr, err := u.q.ImportUser(ctx, storedb.ImportUserParams{
		TelegramID: tgID, GrSubscribed: subscribed, GrMuted: muted, GrHeartbeatOff: heartbeatOff,
	})
	if err = notFound(err); err == ErrNotFound {
		return User{}, false, nil
	} else if err != nil {
		return User{}, false, fmt.Errorf("import user %d: %w", tgID, err)
	}
	return usr, true, nil
}
