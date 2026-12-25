package bot

// Chat interaction: command dispatch, /start, /help, /lang, /status, the
// inline buttons (alert Stop, language picker) and the per-language command
// menu. Every reply is rendered in the user's language (users.lang).

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"jarvis-bot/internal/i18n"
	"jarvis-bot/internal/store"
	"jarvis-bot/internal/tg"
)

const opTimeout = 5 * time.Second

func (b *Bot) handleUpdate(u tg.Update) {
	switch {
	case u.Message != nil:
		b.dispatch(*u.Message)
	case u.Callback != nil:
		b.onCallback(*u.Callback)
	}
}

// dispatch records the sender and routes an incoming command to a global
// handler or the addressed provider's commands. Namespaced commands are
// "/<provider>_<action> <args>".
func (b *Bot) dispatch(m tg.Message) {
	lang := b.recordUser(m)
	chatID, cmd, args := m.ChatID, strings.TrimPrefix(m.Cmd, "/"), m.Args
	switch cmd {
	case "start":
		b.welcome(lang, chatID, m.From.FirstName)
		return
	case "help":
		b.tg.SendTo(chatID, b.helpText(lang))
		b.sendAppButton(lang, chatID)
		return
	case "app", "trains":
		if b.web != nil {
			b.sendAppButton(lang, chatID)
		} else {
			b.tg.SendTo(chatID, i18n.T(lang, "app.not_configured"))
		}
		return
	case "status":
		b.tg.SendTo(chatID, b.statusAll(lang, chatID))
		return
	case "lang", "language":
		b.handleLang(lang, m, args)
		return
	}

	if name, action, ok := strings.Cut(cmd, "_"); ok {
		if p, exists := b.commands[name]; exists {
			if reply := p.Handle(lang, chatID, action, args); reply != "" {
				b.tg.SendTo(chatID, reply)
				return
			}
		}
	}
	b.tg.SendTo(chatID, i18n.T(lang, "unknown_command", "help", b.helpText(lang)))
}

// welcome is /start: the user row already exists (recordUser); a short
// greeting in their language and the "Open app" button.
func (b *Bot) welcome(lang, chatID, firstName string) {
	name := firstName
	if name == "" {
		name = i18n.T(lang, "friend")
	}
	if u := b.appURL(); u != "" {
		b.tg.Reply(chatID, i18n.T(lang, "welcome", "name", name), tg.SendOpts{
			Keyboard: tg.Keyboard{{{Text: i18n.T(lang, "btn.app"), WebAppURL: u}}},
		})
		return
	}
	b.tg.SendTo(chatID, i18n.T(lang, "welcome.no_app", "name", name))
}

// sendAppButton offers the Mini App as an inline button (no-op if disabled).
func (b *Bot) sendAppButton(lang, chatID string) {
	if b.web == nil {
		return
	}
	u := b.appURL()
	if u == "" {
		b.tg.SendTo(chatID, i18n.T(lang, "app.starting"))
		return
	}
	b.tg.SendWebAppButton(chatID, i18n.T(lang, "app.prompt"), i18n.T(lang, "app.button"), u)
}

// statusAll concatenates every provider's status block for the chat.
func (b *Bot) statusAll(lang, chatID string) string {
	var sb strings.Builder
	for _, n := range b.sortedNames() {
		if sb.Len() > 0 {
			sb.WriteString("\n\n")
		}
		sb.WriteString(b.commands[n].StatusLine(lang, chatID))
	}
	return sb.String()
}

func (b *Bot) helpText(lang string) string {
	t := func(key string, kv ...any) string { return i18n.T(lang, key, kv...) }
	var sb strings.Builder
	sb.WriteString(t("help.intro") + "\n\n")
	if b.web != nil {
		sb.WriteString(t("help.app") + "\n\n")
	}
	for _, n := range b.sortedNames() {
		sb.WriteString("• " + n + ":\n")
		for _, k := range []string{"help.start", "help.stop", "help.continue", "help.status", "help.check"} {
			sb.WriteString("   " + t(k, "p", n) + "\n")
		}
		if n == "gr" {
			for _, k := range []string{"help.gr_trains", "help.gr_search", "help.gr_list", "help.gr_cancel", "help.gr_heartbeat"} {
				sb.WriteString("   " + t(k) + "\n")
			}
		}
		sb.WriteString("\n")
	}
	sb.WriteString(t("help.all_status") + "\n" + t("help.lang"))
	return sb.String()
}

// recordUser upserts the sender's users row (profile + last seen) and
// returns the language to answer in. Only private chats are users (identity =
// chat id; in a group the sender is not the chat). A user who blocked the bot
// and now writes again has unblocked it: their paused watches resume.
func (b *Bot) recordUser(m tg.Message) string {
	ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
	defer cancel()
	if m.From.ID == 0 || strconv.FormatInt(m.From.ID, 10) != m.ChatID {
		if id, err := strconv.ParseInt(m.ChatID, 10, 64); err == nil {
			if u, err := b.users.ByTelegramID(ctx, id); err == nil {
				return i18n.Lang(u.Lang)
			}
		}
		return i18n.Lang(m.From.LanguageCode)
	}
	u, err := b.users.UpsertFromTelegram(ctx, m.From.ID, m.From.Username, m.From.FirstName, m.From.LanguageCode)
	if err != nil {
		logger().Error("record user failed", "err", err)
		return i18n.Lang(m.From.LanguageCode)
	}
	if u.BlockedBotAt != nil {
		if err := b.users.Unblock(ctx, u.ID); err != nil {
			logger().Error("unblock user failed", "err", err)
		} else {
			logger().Info("user is back; resumed paused watches", "user_id", u.ID)
		}
	}
	return i18n.Lang(u.Lang)
}

// handleLang is "/lang ru" (set) or "/lang" (inline picker).
func (b *Bot) handleLang(lang string, m tg.Message, args string) {
	want := strings.ToLower(strings.TrimSpace(args))
	if want == "" {
		b.tg.Reply(m.ChatID, i18n.T(lang, "lang.pick"), tg.SendOpts{Keyboard: langKeyboard()})
		return
	}
	if !i18n.Supported(want) {
		b.tg.SendTo(m.ChatID, i18n.T(lang, "lang.bad"))
		return
	}
	if err := b.setLang(m.From.ID, want); err != nil {
		b.tg.SendTo(m.ChatID, i18n.T(lang, "storage_error"))
		return
	}
	b.tg.SendTo(m.ChatID, i18n.T(want, "lang.set"))
}

func langKeyboard() tg.Keyboard {
	row := make([]tg.Button, 0, len(i18n.Langs))
	for _, l := range i18n.Langs {
		row = append(row, tg.Button{Text: i18n.T(l, "lang.name."+l), CallbackData: "lang:" + l})
	}
	return tg.Keyboard{row}
}

func (b *Bot) setLang(tgID int64, lang string) error {
	ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
	defer cancel()
	u, err := b.users.ByTelegramID(ctx, tgID)
	if err != nil {
		return err
	}
	if err := b.users.SetLang(ctx, u.ID, lang); err != nil {
		logger().Error("set lang failed", "err", err)
		return err
	}
	return nil
}

// onCallback handles inline button presses: "stop:<watchID>" and "lang:<code>".
// The presser must own the watch (looked up by their Telegram id, never by
// anything in the callback data).
func (b *Bot) onCallback(c tg.Callback) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	lang := i18n.Default
	user, err := b.users.ByTelegramID(ctx, c.From.ID)
	if err == nil {
		lang = i18n.Lang(user.Lang)
	}
	answer := func(text string) {
		if err := b.tg.AnswerCallbackQuery(ctx, c.ID, text); err != nil {
			logger().Warn("answer callback", "err", err)
		}
	}
	action, arg, _ := strings.Cut(c.Data, ":")
	switch action {
	case "stop":
		id, perr := strconv.ParseInt(arg, 10, 64)
		if perr != nil || err != nil {
			answer(i18n.T(lang, "cb.not_found"))
			return
		}
		w, gerr := b.watches.Get(ctx, user.ID, id)
		if gerr != nil || w.Status != store.StatusActive {
			if gerr != nil && !errors.Is(gerr, store.ErrNotFound) {
				logger().Error("stop button: get watch", "err", gerr)
			}
			answer(i18n.T(lang, "cb.not_found"))
			return
		}
		if ok, cerr := b.watches.Cancel(ctx, user.ID, id); cerr != nil || !ok {
			answer(i18n.T(lang, "cb.not_found"))
			return
		}
		answer(i18n.T(lang, "cb.stopped_toast"))
		if c.MessageID != 0 {
			if err := b.tg.EditMessageText(ctx, c.ChatID, c.MessageID, i18n.T(lang, "cb.stopped", "id", id), tg.SendOpts{}); err != nil {
				logger().Warn("edit stopped message", "err", err)
			}
		}
	case "lang":
		if !i18n.Supported(arg) || err != nil || b.users.SetLang(ctx, user.ID, arg) != nil {
			answer(i18n.T(lang, "lang.bad"))
			return
		}
		answer(i18n.T(arg, "lang.set"))
		if c.MessageID != 0 {
			_ = b.tg.EditMessageText(ctx, c.ChatID, c.MessageID, i18n.T(arg, "lang.set"), tg.SendOpts{})
		}
	default:
		answer(i18n.T(lang, "cb.unknown"))
	}
}

// menuCommands is the bot's command menu.
var menuCommands = []string{"start", "help", "app", "status", "lang", "gr_trains", "gr_search", "gr_list", "gr_check", "gr_cancel"}

// setCommandMenus publishes the command menu in every language (and English
// as the default for other client languages).
func (b *Bot) setCommandMenus(ctx context.Context) {
	for _, lang := range append([]string{""}, i18n.Langs...) {
		l := lang
		if l == "" {
			l = i18n.Default
		}
		cmds := make([]tg.Command, 0, len(menuCommands))
		for _, c := range menuCommands {
			if strings.HasPrefix(c, "gr_") && b.commands["gr"] == nil {
				continue
			}
			cmds = append(cmds, tg.Command{Command: c, Description: i18n.T(l, "cmd."+c)})
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		if err := b.tg.SetMyCommands(cctx, cmds, lang); err != nil {
			logger().Warn("setMyCommands", "lang", lang, "err", err)
		}
		cancel()
	}
}
