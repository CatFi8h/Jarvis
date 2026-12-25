// Package bot is the application service: it takes the loaded config and the
// database, wires the Telegram client, the watch providers and scheduler, the
// notification sender and the per-provider command handlers, and owns the
// runtime lifecycle (scheduler + sender goroutines + the single command
// listener). main is just an entrypoint that constructs a Bot and runs it.
package bot

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"jarvis-bot/internal/gr"
	"jarvis-bot/internal/nike"
	"jarvis-bot/internal/notify"
	"jarvis-bot/internal/platform/config"
	platformlog "jarvis-bot/internal/platform/log"
	grprov "jarvis-bot/internal/providers/gr"
	nikeprov "jarvis-bot/internal/providers/nike"
	"jarvis-bot/internal/store"
	"jarvis-bot/internal/tg"
	"jarvis-bot/internal/watch"
	"jarvis-bot/internal/webapp"
)

// Commands is a provider's chat interface: /<name>_<action> handling and a
// per-chat status block.
type Commands interface {
	Name() string
	Handle(chatID, action, args string) string
	StatusLine(chatID string) string
}

// Bot wires the Telegram client, scheduler, sender and command handlers, and
// routes incoming commands to the addressed handler.
type Bot struct {
	tg       *tg.Telegram
	users    UserStore
	commands map[string]Commands
	sched    *watch.Scheduler
	sender   *notify.DirectSender
	help     string // precomputed help/usage text

	web           *webapp.Server // Mini App backend; nil when the Mini App is off
	webURL        atomic.Value   // string: public HTTPS URL of the Mini App ("" until known)
	tunnelMetrics string         // cloudflared metrics URL to discover webURL from, if any
}

// UserStore records who talks to the bot (users rows).
type UserStore interface {
	UpsertFromTelegram(ctx context.Context, tgID int64, username, firstName, lang string) (store.User, error)
}

// subscriber is implemented by command handlers that can opt a chat in without
// a command (TELEGRAM_CHAT_ID bootstrap).
type subscriber interface {
	Subscribe(chatID string) error
}

// New is the composition root: it builds the repositories, the enabled
// providers (DISABLED_PROVIDERS turns one off; nike also needs its product
// config), one scheduler over all of them, the temporary notification sender
// and the command handlers. It errors if no provider is enabled.
func New(cfg *config.Config, db store.DBTX) (*Bot, error) {
	log := logger()
	token := cfg.Telegram.Token

	users := store.NewUsers(db)
	watches := store.NewWatches(db)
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
	nikeOn := false
	if disabled["nike"] {
		log.Info("nike disabled via DISABLED_PROVIDERS")
	} else {
		nikeOn = true
		providers = append(providers, nikeprov.New())
	}
	if len(providers) == 0 {
		return nil, fmt.Errorf("no providers enabled — check DISABLED_PROVIDERS (see .env.example)")
	}

	sched := watch.NewScheduler(watch.NewRegistry(providers...),
		watch.NewPGStore(watches, store.NewPolls(db), store.NewNotifications(db)),
		watch.SettingsFrom{S: store.NewSettings(db)}, nil)

	commands := map[string]Commands{}
	var grApp *gr.App
	if grp != nil {
		grApp = gr.New(grp, gr.NewDBStore(users, watches), sched)
		commands[grApp.Name()] = grApp
	}
	if nikeOn {
		if app, err := nike.New(cfg.Nike, nike.NewDBStore(cfg.Nike, users, watches), sched); err != nil {
			// The provider still polls existing nike watches; only new
			// subscriptions need the product config.
			log.Warn("nike commands disabled", "err", err)
		} else {
			commands[app.Name()] = app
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

	b := &Bot{tg: tgc, users: users, commands: commands, sched: sched,
		sender: notify.NewDirectSender(store.NewNotifications(db), tgc)}
	b.webURL.Store("")

	// Optional Telegram Mini App: needs a public HTTPS URL that fronts the local
	// listener (WEBAPP_ADDR) — either fixed (WEBAPP_URL, e.g. a reverse proxy) or
	// discovered from a cloudflared quick tunnel (WEBAPP_TUNNEL_METRICS).
	webURL, metrics := cfg.WebApp.URL, cfg.WebApp.TunnelMetrics
	if webURL != "" || metrics != "" {
		if grApp == nil {
			log.Warn("webapp disabled: Mini App is configured but gr is not")
		} else {
			b.web = webapp.New(cfg.WebApp.Addr, token, grApp)
			if webURL != "" {
				b.webURL.Store(webURL)
			} else {
				b.tunnelMetrics = metrics
			}
		}
	}

	b.help = b.helpText()
	return b, nil
}

func logger() *slog.Logger { return platformlog.For("bot") }

// Run starts the scheduler and the notification sender, then blocks on the
// single Telegram command listener until ctx is cancelled.
func (b *Bot) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for name, fn := range map[string]func(context.Context){"scheduler": b.sched.Run, "sender": b.sender.Run} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runSafe(ctx, name, fn)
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
	if b.web != nil {
		go b.web.Run(ctx)
		if b.tunnelMetrics != "" {
			go b.watchTunnel(ctx, b.tunnelMetrics)
		} else if err := b.tg.SetMenuButton("🚆 Trains", b.appURL()); err != nil {
			logger().Warn("menu button", "err", err)
		}
	}
	logger().Info("started", "commands", strings.Join(b.sortedNames(), ", "))
	b.tg.Listen(ctx, b.dispatch)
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

// stopWait bounds how long Run waits for background loops after ctx ends.
const stopWait = 5 * time.Second

// dispatch records the sender and routes an incoming command to a global
// handler or the addressed provider's commands. Namespaced commands are
// "/<provider>_<action> <args>".
func (b *Bot) dispatch(m tg.Message) {
	b.recordUser(m)
	chatID, cmd, args := m.ChatID, strings.TrimPrefix(m.Cmd, "/"), m.Args
	switch cmd {
	case "start", "help":
		b.tg.SendTo(chatID, b.help)
		b.sendAppButton(chatID)
		return
	case "app", "trains":
		if b.web != nil {
			b.sendAppButton(chatID)
		} else {
			b.tg.SendTo(chatID, "Mini App is not configured (WEBAPP_URL / WEBAPP_TUNNEL_METRICS unset).")
		}
		return
	case "status":
		b.tg.SendTo(chatID, b.statusAll(chatID))
		return
	}

	if name, action, ok := strings.Cut(cmd, "_"); ok {
		if p, exists := b.commands[name]; exists {
			if reply := p.Handle(chatID, action, args); reply != "" {
				b.tg.SendTo(chatID, reply)
				return
			}
		}
	}
	b.tg.SendTo(chatID, "Unknown command.\n\n"+b.help)
}

// sendAppButton offers the Mini App as an inline button (no-op if disabled).
func (b *Bot) sendAppButton(chatID string) {
	if b.web == nil {
		return
	}
	u := b.appURL()
	if u == "" {
		b.tg.SendTo(chatID, "🚆 Mini App is still starting up — try /app again in a few seconds.")
		return
	}
	b.tg.SendWebAppButton(chatID,
		"🚆 Tap below to pick a direction, date and train with buttons — no typing needed:",
		"Open Train Watch", u)
}

// appURL is the Mini App's current public URL, "" while not yet discovered.
func (b *Bot) appURL() string { return b.webURL.Load().(string) }

// statusAll concatenates every provider's status line for the requesting chat.
func (b *Bot) statusAll(chatID string) string {
	var sb strings.Builder
	for _, n := range b.sortedNames() {
		if sb.Len() > 0 {
			sb.WriteString("\n\n")
		}
		sb.WriteString(b.commands[n].StatusLine(chatID))
	}
	return sb.String()
}

func (b *Bot) helpText() string {
	var sb strings.Builder
	sb.WriteString("👋 Jarvis bot. Available watches — subscribe to whichever you want:\n\n")
	if b.web != nil {
		sb.WriteString("🚆 Easiest way to watch trains: /app — opens the Train Watch Mini App (all buttons, no typing).\n\n")
	}
	for _, n := range b.sortedNames() {
		sb.WriteString("• " + n + ":\n")
		sb.WriteString("   /" + n + "_start – subscribe & show current state\n")
		sb.WriteString("   /" + n + "_stop – pause alerts\n")
		sb.WriteString("   /" + n + "_continue – resume alerts\n")
		sb.WriteString("   /" + n + "_status – current state\n")
		sb.WriteString("   /" + n + "_check – check right now\n")
		if n == "gr" {
			sb.WriteString("   /gr_trains tb|bt <date> – list trains & seats (tb = Tbilisi→Batumi, bt = Batumi→Tbilisi)\n")
			sb.WriteString("   /gr_search tb|bt <date> <HH:MM and/or train №> – watch a train (run several at once)\n")
			sb.WriteString("   /gr_list – your active searches\n")
			sb.WriteString("   /gr_cancel <id|all> – stop a search\n")
			sb.WriteString("   /gr_heartbeat_off | /gr_heartbeat_on – periodic pings\n")
		}
		sb.WriteString("\n")
	}
	sb.WriteString("/status – state of everything you watch")
	return sb.String()
}

func (b *Bot) sortedNames() []string {
	names := make([]string, 0, len(b.commands))
	for n := range b.commands {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// recordUser upserts the sender's users row (profile + last seen). Only for
// private chats: a user's identity is their chat (users.telegram_id = chat id),
// and in a group the sender is not the chat. A storage error is logged and the
// command still runs.
func (b *Bot) recordUser(m tg.Message) {
	if m.From.ID == 0 || strconv.FormatInt(m.From.ID, 10) != m.ChatID {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := b.users.UpsertFromTelegram(ctx, m.From.ID, m.From.Username, m.From.FirstName, m.From.LanguageCode); err != nil {
		logger().Error("record user failed", "err", err)
	}
}
