// Package nike is the Nike feature of the bot: /nike_* commands. A chat's
// subscription is a `watches` row (provider "nike") for the product configured
// in env (GROUP_KEY, STYLE_COLOR, TARGET_SIZES, MARKETPLACE, LANGUAGE); the
// watch scheduler polls Nike through internal/providers/nike and queues
// restock alerts. Disabled by default (DISABLED_PROVIDERS=nike).
package nike

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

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
	storeTimeout    = 10 * time.Second
	checkTimeout    = 60 * time.Second
	storageErrReply = "⚠️ Storage problem — please try again in a moment."
)

func logger() *slog.Logger { return platformlog.For(name) }

// Subscribe opts a chat in to Nike (bootstrap via TELEGRAM_CHAT_ID).
func (a *App) Subscribe(chatID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	return a.store.Subscribe(ctx, chatID)
}

func (a *App) sizesLabel() string {
	if a.cfg.TargetSizes == nil {
		return "all"
	}
	return strings.Join(SizesOf(a.cfg), ", ")
}

// check polls the chat's watch now and renders the watched sizes.
func (a *App) checkChat(chatID string) string {
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	w, ok, err := a.store.Watch(ctx, chatID)
	if err != nil {
		logger().Error("storage error", "op", "watch", "err", err)
		return storageErrReply
	}
	if !ok {
		return "Not subscribed — send /nike_start first."
	}
	res, err := a.check.CheckNow(ctx, w.ID)
	if err != nil {
		return "⚠️ nike check failed: " + err.Error()
	}
	r := res[w.ID]
	if r.Err != nil {
		return "⚠️ nike check failed: " + r.Err.Error()
	}
	sizes, _ := r.Match.Details.([]nikeprov.SizeStatus)
	pr, _ := r.Params.(*nikeprov.Params)
	if pr == nil {
		return r.Match.Summary
	}
	return nikeprov.Summarize(pr, sizes)
}

// Handle processes /nike_<action> commands for one chat.
func (a *App) Handle(chatID, action, args string) string {
	switch action {
	case "start":
		if err := a.Subscribe(chatID); err != nil {
			logger().Error("storage error", "op", "subscribe", "err", err)
			return storageErrReply
		}
		ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
		iv := a.check.Interval(ctx, name)
		cancel()
		return fmt.Sprintf("👟 Subscribed to Nike. Watching %s (sizes: %s) every %s.\nCurrent stock:\n%s",
			a.cfg.StyleColor, a.sizesLabel(), iv, a.checkChat(chatID))
	case "stop", "continue":
		ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
		defer cancel()
		if err := a.store.SetMuted(ctx, chatID, action == "stop"); err != nil {
			logger().Error("storage error", "op", "mute", "err", err)
			return storageErrReply
		}
		if action == "stop" {
			return "🔕 Nike alerts paused for this chat. Send /nike_continue to resume."
		}
		return "🔔 Nike alerts resumed."
	case "status":
		return a.StatusLine(chatID)
	case "check":
		return "Checking Nike now…\n" + a.checkChat(chatID)
	default:
		return ""
	}
}

// StatusLine reports the Nike state for a chat.
func (a *App) StatusLine(chatID string) string {
	ps, _ := a.check.State(name)
	when := "never"
	if !ps.LastPoll.IsZero() {
		when = ps.LastPoll.Format("15:04:05") + fmt.Sprintf(" (%s ago)", time.Since(ps.LastPoll).Round(time.Second))
	}
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	p, err := a.store.Prefs(ctx, chatID)
	if err != nil {
		logger().Error("storage error", "op", "prefs", "err", err)
	}
	res := "—"
	if w, ok, _ := a.store.Watch(ctx, chatID); ok && w.LastResult != "" {
		res = w.LastResult
	}
	return fmt.Sprintf("👟 Nike — %s (sizes: %s)\nPolls: %d\nLast: %s\nStock: %s\nYour subscription: %s | alerts: %s",
		a.cfg.StyleColor, a.sizesLabel(), ps.Polls, when, res,
		onoff(p.Subscribed), onoff(p.Subscribed && !p.Muted))
}

func onoff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}
