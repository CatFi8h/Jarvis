// Package bot is the application service: it takes the loaded config and the
// database, wires the Telegram client, the watch providers and scheduler, the
// notification sender and the per-provider command handlers, and owns the
// runtime lifecycle. main is just an entrypoint that constructs a Bot and runs
// it.
//
// Only one instance may long-poll Telegram, poll upstream sites and send
// notifications, so those run under the Postgres leader lock
// (db.RunAsLeader); every instance serves the Mini App HTTP API.
package bot

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jarvis-bot/internal/api"
	"jarvis-bot/internal/auth"
	"jarvis-bot/internal/gr"
	"jarvis-bot/internal/i18n"
	"jarvis-bot/internal/nike"
	"jarvis-bot/internal/notify"
	"jarvis-bot/internal/platform/buildinfo"
	"jarvis-bot/internal/platform/config"
	"jarvis-bot/internal/platform/db"
	platformlog "jarvis-bot/internal/platform/log"
	grprov "jarvis-bot/internal/providers/gr"
	nikeprov "jarvis-bot/internal/providers/nike"
	"jarvis-bot/internal/store"
	"jarvis-bot/internal/tg"
	"jarvis-bot/internal/watch"
	"jarvis-bot/internal/webui"
)

// Commands is a provider's chat interface: /<name>_<action> handling and a
// per-chat status block, both rendered in the caller's language.
type Commands interface {
	Name() string
	Handle(lang, chatID, action, args string) string
	StatusLine(lang, chatID string) string
}

// UserStore is what the bot needs from the users repository.
type UserStore interface {
	UpsertFromTelegram(ctx context.Context, tgID int64, username, firstName, lang string) (store.User, error)
	ByTelegramID(ctx context.Context, tgID int64) (store.User, error)
	SetLang(ctx context.Context, id int64, lang string) error
	Unblock(ctx context.Context, id int64) error
}

// WatchStore is what the Stop button needs (always scoped to the user).
type WatchStore interface {
	Get(ctx context.Context, userID, id int64) (store.Watch, error)
	Cancel(ctx context.Context, userID, id int64) (bool, error)
}

// Bot wires the Telegram client, scheduler, sender and command handlers, and
// routes incoming updates.
type Bot struct {
	tg        *tg.Telegram
	pool      *pgxpool.Pool // leader lock; nil in tests
	users     UserStore
	watches   WatchStore
	commands  map[string]Commands
	sched     *watch.Scheduler
	sender    *notify.Sender
	sessions  *store.Sessions  // expired-session cleanup job
	retention *store.Retention // daily deletion of old poll runs, snapshots, notifications
	leader    atomic.Bool      // true while this instance holds the leader lock
	ops       *api.OpsServer   // /healthz + /readyz when the Mini App is off

	web           *api.Server  // REST API + Mini App; nil when the Mini App is off
	botUser       atomic.Value // string: the bot's @username (from getMe), "" until known
	webURL        atomic.Value // string: public HTTPS URL of the Mini App ("" until known)
	tunnelMetrics string       // cloudflared metrics URL to discover webURL from, if any
}

// subscriber is implemented by command handlers that can opt a chat in without
// a command (TELEGRAM_CHAT_ID bootstrap).
type subscriber interface {
	Subscribe(chatID string) error
}

// New is the composition root: it builds the repositories, the enabled
// providers (DISABLED_PROVIDERS turns one off; nike also needs its product
// config), one scheduler over all of them, the outbox sender and the command
// handlers. It errors if no provider is enabled.
func New(cfg *config.Config, pool *pgxpool.Pool) (*Bot, error) {
	log := logger()
	token := cfg.Telegram.Token

	users := store.NewUsers(pool).WithAdmins(cfg.Telegram.AdminIDs)
	watches := store.NewWatches(pool)
	settings := store.NewSettings(pool)
	quotas := auth.NewQuotas(watches, settings)
	tgc := &tg.Telegram{Token: token, HTTP: &http.Client{Timeout: 20 * time.Second}}

	disabled := cfg.Providers.Disabled
	var providers []watch.Provider
	var grp *grprov.Provider
	if disabled["gr"] {
		log.Info("gr disabled via DISABLED_PROVIDERS")
	} else {
		grp = grprov.New(cfg.GR)
		providers = append(providers, grp)
	}
	nikeOn := !disabled["nike"]
	if nikeOn {
		providers = append(providers, nikeprov.New())
	} else {
		log.Info("nike disabled via DISABLED_PROVIDERS")
	}
	if len(providers) == 0 {
		return nil, fmt.Errorf("no providers enabled — check DISABLED_PROVIDERS (see .env.example)")
	}

	sched := watch.NewScheduler(watch.NewRegistry(providers...),
		watch.NewPGStore(watches, store.NewPolls(pool), store.NewNotifications(pool)),
		watch.SettingsFrom{S: settings}, nil)

	commands := map[string]Commands{}
	var grApp *gr.App
	var nikeApp *nike.App
	if grp != nil {
		grApp = gr.New(grp, gr.NewDBStore(users, watches, quotas), sched)
		commands[grApp.Name()] = grApp
	}
	if nikeOn {
		if app, err := nike.New(cfg.Nike, nike.NewDBStore(cfg.Nike, users, watches, quotas), sched); err != nil {
			// The provider still polls existing nike watches; only new
			// subscriptions need the product config.
			log.Warn("nike commands disabled", "err", err)
		} else {
			commands[app.Name()] = app
			nikeApp = app
		}
	}
	if len(commands) == 0 {
		return nil, fmt.Errorf("no commands available — configure gr or nike (see .env.example)")
	}

	// Optional bootstrap subscriber from .env (legacy single-chat setups).
	if chat := cfg.Telegram.BootstrapChatID; chat != "" {
		for n, c := range commands {
			if s, ok := c.(subscriber); ok {
				if err := s.Subscribe(chat); err != nil {
					log.Warn("bootstrap subscribe failed", "provider", n, "err", err)
				}
			}
		}
	}

	b := &Bot{tg: tgc, pool: pool, users: users, watches: watches, commands: commands, sched: sched,
		sessions: store.NewSessions(pool), retention: store.NewRetention(pool, settings)}
	b.webURL.Store("")
	b.botUser.Store("")
	b.sender = notify.New(store.NewOutbox(pool), tgc, b.appURL)

	// Optional Telegram Mini App: needs a public HTTPS URL that fronts the local
	// listener (WEBAPP_ADDR) — either fixed (WEBAPP_URL, e.g. a reverse proxy) or
	// discovered from a cloudflared quick tunnel (WEBAPP_TUNNEL_METRICS).
	webURL, metrics := cfg.WebApp.URL, cfg.WebApp.TunnelMetrics
	if webURL != "" || metrics != "" {
		if grApp == nil {
			log.Warn("webapp disabled: Mini App is configured but gr is not")
		} else {
			names := make([]string, 0, len(providers))
			for _, p := range providers {
				names = append(names, p.Name())
			}
			deps := api.Deps{
				Auth: auth.NewService(token, users, store.NewSessions(pool), store.NewAudit(pool)),
				GR:   grApp, Check: sched, Users: users, Watches: watches, Reads: store.NewReads(pool),
				Settings: settings, Audit: store.NewAudit(pool), Quotas: quotas,
				Providers: names, AppURL: b.appURL, BotName: b.botName, Web: webui.Handler(), Ready: b.ready,
			}
			if nikeApp != nil {
				deps.Nike = nikeApp
			}
			b.web = api.New(cfg.WebApp.Addr, deps)
			if webURL != "" {
				b.webURL.Store(webURL)
			} else {
				b.tunnelMetrics = metrics
			}
		}
	}
	if b.web == nil {
		b.ops = api.NewOps(cfg.WebApp.Addr, b.ready)
	}
	return b, nil
}

// ready is /readyz: the database answers and the schema is current.
func (b *Bot) ready(ctx context.Context) api.ReadyState {
	st := api.ReadyState{DB: "ok", Migrations: "ok", Leader: b.leader.Load(), Version: buildinfo.Version,
		Commit: buildinfo.Commit, StartedAt: buildinfo.Started(), UptimeSec: int64(time.Since(buildinfo.Started()).Seconds())}
	if b.pool == nil {
		st.DB, st.Migrations = "error", "error"
		return st
	}
	if err := b.pool.Ping(ctx); err != nil {
		st.DB, st.Migrations = "error", "error"
		logger().Warn("readyz: db ping", "err", err)
		return st
	}
	sqlDB := db.SQL(b.pool) // adapter over the pool; Close leaves the pool open
	defer func() { _ = sqlDB.Close() }()
	switch pending, err := store.Pending(ctx, sqlDB); {
	case err != nil:
		st.Migrations = "error"
		logger().Warn("readyz: migration status", "err", err)
	case pending:
		st.Migrations = "pending"
	}
	st.OK = st.DB == "ok" && st.Migrations == "ok"
	return st
}

func logger() *slog.Logger { return platformlog.For("bot") }

// botName is the bot's @username ("" until getMe answered).
func (b *Bot) botName() string { return b.botUser.Load().(string) }

// fetchBotName asks Telegram for the bot's username, retrying until it works
// or ctx ends (the web login needs it; nothing else blocks on it).
func (b *Bot) fetchBotName(ctx context.Context) {
	for wait := time.Second; ctx.Err() == nil; wait = min(2*wait, time.Minute) {
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		name, err := b.tg.GetMe(cctx)
		cancel()
		if err == nil && name != "" {
			b.botUser.Store(name)
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

// Run serves the Mini App on every instance and, while this instance holds
// the leader lock, the Telegram listener, scheduler and sender. It returns when
// ctx is cancelled.
func (b *Bot) Run(ctx context.Context) {
	logger().Info("starting", "version", buildinfo.Version, "commit", buildinfo.Commit)
	if b.web != nil {
		go b.fetchBotName(ctx)
		go b.web.Run(ctx)
	} else if b.ops != nil {
		go b.ops.Run(ctx)
	}
	db.RunAsLeader(ctx, b.pool, db.LeaderLockKey, db.LeaderRetry, b.lead)
}

// lead runs the single-instance parts until lctx ends.
func (b *Bot) lead(lctx context.Context) {
	b.leader.Store(true)
	defer b.leader.Store(false)
	var wg sync.WaitGroup
	for name, fn := range map[string]func(context.Context){"scheduler": b.sched.Run, "sender": b.sender.Run, "jobs": b.runJobs} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runSafe(lctx, name, fn)
		}()
	}
	// After the listener stops, let the loops finish their current step while
	// the database is still open (the whole shutdown must stay under 10 s).
	defer func() {
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(stopWait):
			logger().Warn("background loops still stopping, exiting anyway")
		}
	}()

	b.setCommandMenus(lctx)
	if b.web != nil {
		if b.tunnelMetrics != "" {
			go b.watchTunnel(lctx, b.tunnelMetrics)
		} else if err := b.tg.SetMenuButton(i18n.T(i18n.Default, "menu.button"), b.appURL()); err != nil {
			logger().Warn("menu button", "err", err)
		}
	}
	logger().Info("listening", "commands", strings.Join(b.sortedNames(), ", "))
	b.tg.Listen(lctx, b.handleUpdate)
}

// runSafe runs a background loop, recovering from a panic so it can't take
// the process down.
func runSafe(ctx context.Context, name string, fn func(context.Context)) {
	defer func() {
		if r := recover(); r != nil {
			logger().Error("background loop panicked", "loop", name, "panic", r)
		}
	}()
	fn(ctx)
}

// runJobs runs periodic maintenance at start and then daily: expired
// sessions are deleted and old rows go by the retention.* settings.
func (b *Bot) runJobs(ctx context.Context) {
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		if b.retention != nil {
			res, err := b.retention.Run(ctx, time.Now())
			switch {
			case err != nil && ctx.Err() == nil:
				logger().Error("retention", "err", err)
			case res.PollRuns+res.Snapshots+res.Notifications > 0:
				logger().Info("retention deleted old rows", "poll_runs", res.PollRuns,
					"seat_snapshots", res.Snapshots, "notifications", res.Notifications)
			}
		}
		if b.sessions != nil {
			n, err := b.sessions.DeleteExpired(ctx)
			switch {
			case err != nil && ctx.Err() == nil:
				logger().Error("session cleanup", "err", err)
			case n > 0:
				logger().Info("deleted expired sessions", "count", n)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// stopWait bounds how long lead waits for background loops after ctx ends.
const stopWait = 5 * time.Second

// appURL is the Mini App's current public URL, "" while not yet discovered.
func (b *Bot) appURL() string {
	if b.web == nil {
		return ""
	}
	return b.webURL.Load().(string)
}

func (b *Bot) sortedNames() []string {
	names := make([]string, 0, len(b.commands))
	for n := range b.commands {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
