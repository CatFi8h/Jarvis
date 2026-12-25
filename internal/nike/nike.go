// Package nike is the Nike feature of the bot: /nike_* commands. A chat's
// subscription is a `watches` row (provider "nike") for the product configured
// in env (GROUP_KEY, STYLE_COLOR, TARGET_SIZES, MARKETPLACE, LANGUAGE); the
// watch scheduler polls Nike through internal/providers/nike and queues
// restock alerts. Disabled by default (DISABLED_PROVIDERS=nike).
package nike

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"jarvis-bot/internal/i18n"
	cfgpkg "jarvis-bot/internal/platform/config"
	platformlog "jarvis-bot/internal/platform/log"
	nikeprov "jarvis-bot/internal/providers/nike"
	"jarvis-bot/internal/watch"
)

const name = nikeprov.Name

// Checker is what the commands need from the watch scheduler.
type Checker interface {
	CheckNow(ctx context.Context, ids ...int64) (map[int64]watch.CheckResult, error)
	Interval(ctx context.Context, provider string) time.Duration
	State(provider string) (watch.ProviderState, bool)
}

// App serves the nike commands.
type App struct {
	cfg   cfgpkg.Nike
	store Store
	check Checker
}

// validate reports the first missing required setting. Missing Nike config
// isn't a process-level error (the bot just skips this feature).
func validate(c cfgpkg.Nike) error {
	switch {
	case c.GroupKey == "":
		return errors.New("GROUP_KEY is required (e.g. GbnAW5Hb)")
	case c.StyleColor == "":
		return errors.New("STYLE_COLOR is required (e.g. IF2857-600)")
	case c.TargetSizesRaw == "":
		return errors.New(`TARGET_SIZES is required (e.g. "10,10.5" or "*")`)
	}
	return nil
}

// New builds the nike app; it errors when the product isn't configured.
func New(cfg cfgpkg.Nike, st Store, check Checker) (*App, error) {
	if err := validate(cfg); err != nil {
		return nil, err
	}
	return &App{cfg: cfg, store: st, check: check}, nil
}

func (a *App) Name() string { return name }

const (
	storeTimeout = 10 * time.Second
	checkTimeout = 60 * time.Second
)

func logger() *slog.Logger { return platformlog.For(name) }

// Subscribe opts a chat in to Nike (bootstrap via TELEGRAM_CHAT_ID).
func (a *App) Subscribe(chatID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	return a.store.Subscribe(ctx, chatID)
}

func (a *App) sizesLabel(lang string) string {
	if a.cfg.TargetSizes == nil {
		return i18n.T(lang, "nike.all_sizes")
	}
	return strings.Join(SizesOf(a.cfg), ", ")
}

// checkChat polls the chat's watch now and renders the watched sizes.
func (a *App) checkChat(lang, chatID string) string {
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	w, ok, err := a.store.Watch(ctx, chatID)
	if err != nil {
		logger().Error("storage error", "op", "watch", "err", err)
		return i18n.T(lang, "storage_error")
	}
	if !ok {
		return i18n.T(lang, "nike.not_subscribed")
	}
	res, err := a.check.CheckNow(ctx, w.ID)
	if err != nil {
		return i18n.T(lang, "nike.check_failed", "error", err.Error())
	}
	r := res[w.ID]
	if r.Err != nil {
		return i18n.T(lang, "nike.check_failed", "error", r.Err.Error())
	}
	sizes, _ := r.Match.Details.([]nikeprov.SizeStatus)
	pr, _ := r.Params.(*nikeprov.Params)
	if pr == nil {
		return i18n.Render(lang, r.Match.Msg)
	}
	if s := nikeprov.Summarize(pr, sizes); s != "" {
		return s
	}
	return i18n.T(lang, "nike.none_watched")
}

// Handle processes /nike_<action> commands for one chat, replying in lang.
func (a *App) Handle(lang, chatID, action, args string) string {
	switch action {
	case "start":
		if err := a.Subscribe(chatID); err != nil {
			logger().Error("storage error", "op", "subscribe", "err", err)
			return i18n.T(lang, "storage_error")
		}
		ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
		iv := a.check.Interval(ctx, name)
		cancel()
		return i18n.T(lang, "nike.subscribed", "style", a.cfg.StyleColor, "sizes", a.sizesLabel(lang),
			"interval", iv, "stock", a.checkChat(lang, chatID))
	case "stop", "continue":
		ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
		defer cancel()
		if err := a.store.SetMuted(ctx, chatID, action == "stop"); err != nil {
			logger().Error("storage error", "op", "mute", "err", err)
			return i18n.T(lang, "storage_error")
		}
		if action == "stop" {
			return i18n.T(lang, "nike.muted")
		}
		return i18n.T(lang, "nike.unmuted")
	case "status":
		return a.StatusLine(lang, chatID)
	case "check":
		return i18n.T(lang, "nike.checking", "stock", a.checkChat(lang, chatID))
	default:
		return ""
	}
}

// StatusLine reports the Nike state for a chat, in lang.
func (a *App) StatusLine(lang, chatID string) string {
	ps, _ := a.check.State(name)
	when := i18n.T(lang, "never")
	if !ps.LastPoll.IsZero() {
		when = i18n.T(lang, "ago", "time", ps.LastPoll.Format("15:04:05"), "ago", time.Since(ps.LastPoll).Round(time.Second))
	}
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	p, err := a.store.Prefs(ctx, chatID)
	if err != nil {
		logger().Error("storage error", "op", "prefs", "err", err)
	}
	res := "—"
	if w, ok, _ := a.store.Watch(ctx, chatID); ok && w.ResultMsg.Key != "" {
		res = i18n.Render(lang, w.ResultMsg)
	} else if ok && w.LastResult != "" {
		res = w.LastResult
	}
	onoff := func(on bool) string {
		if on {
			return i18n.T(lang, "on")
		}
		return i18n.T(lang, "off")
	}
	return i18n.T(lang, "nike.status", "style", a.cfg.StyleColor, "sizes", a.sizesLabel(lang), "polls", ps.Polls,
		"last", when, "stock", res, "sub", onoff(p.Subscribed), "alerts", onoff(p.Subscribed && !p.Muted))
}
