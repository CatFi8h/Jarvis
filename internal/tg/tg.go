// Package tg is a small Telegram Bot API client: send / edit messages (plain
// or HTML, with inline keyboards), answer callback queries, set the command
// menu and menu button, and long-poll for updates (commands and button
// presses). One bot token allows exactly one getUpdates listener, so the
// process runs a single Listen loop (on the leader instance).
package tg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	platformlog "jarvis-bot/internal/platform/log"
)

// DefaultAPIBase is the Bot API endpoint.
const DefaultAPIBase = "https://api.telegram.org"

// Telegram is a Bot API client.
type Telegram struct {
	Token   string
	HTTP    *http.Client
	APIBase string // "" = DefaultAPIBase (tests point it at a fake server)
}

// APIError is an unsuccessful Bot API answer.
type APIError struct {
	Code        int // error_code / HTTP status: 403 = user blocked the bot, 429 = too many requests
	Description string
	RetryAfter  time.Duration // from parameters.retry_after on 429
}

func (e *APIError) Error() string { return fmt.Sprintf("telegram: %d %s", e.Code, e.Description) }

// Blocked reports whether the error means the user blocked the bot (or the
// chat is otherwise unreachable for good).
func (e *APIError) Blocked() bool { return e.Code == http.StatusForbidden }

// Escape escapes text for parse mode HTML.
func Escape(s string) string { return html.EscapeString(s) }

// call POSTs a method with a JSON body and decodes result into out (may be nil).
func (t *Telegram) call(ctx context.Context, method string, body any, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	base := t.APIBase
	if base == "" {
		base = DefaultAPIBase
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/bot"+t.Token+"/"+method, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("telegram %s: bad request", method)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.HTTP.Do(req)
	if err != nil {
		// The URL contains the token; report only the transport failure.
		var ue *url.Error
		if errors.As(err, &ue) {
			return fmt.Errorf("telegram %s: %w", method, ue.Err)
		}
		return fmt.Errorf("telegram %s: request failed", method)
	}
	defer resp.Body.Close()
	var env struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil || !env.OK {
		code := env.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		desc := env.Description
		if desc == "" && err != nil {
			desc = "unreadable response"
		}
		return &APIError{Code: code, Description: desc, RetryAfter: time.Duration(env.Parameters.RetryAfter) * time.Second}
	}
	if out != nil && len(env.Result) > 0 {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

// Button is one inline keyboard button: exactly one of URL, CallbackData,
// WebAppURL is set.
type Button struct {
	Text         string
	URL          string
	CallbackData string
	WebAppURL    string
}

func (b Button) MarshalJSON() ([]byte, error) {
	m := map[string]any{"text": b.Text}
	switch {
	case b.URL != "":
		m["url"] = b.URL
	case b.WebAppURL != "":
		m["web_app"] = map[string]string{"url": b.WebAppURL}
	default:
		m["callback_data"] = b.CallbackData
	}
	return json.Marshal(m)
}

// Keyboard is rows of inline buttons.
type Keyboard [][]Button

// SendOpts are optional sendMessage parameters.
type SendOpts struct {
	HTML      bool // parse_mode HTML (escape dynamic text with Escape)
	Keyboard  Keyboard
	NoPreview bool
}

func messageBody(text string, o SendOpts) map[string]any {
	body := map[string]any{"text": text, "disable_web_page_preview": o.NoPreview}
	if o.HTML {
		body["parse_mode"] = "HTML"
	}
	if len(o.Keyboard) > 0 {
		body["reply_markup"] = map[string]any{"inline_keyboard": o.Keyboard}
	}
	return body
}

// SendMessage sends text to a chat and returns the new message id.
func (t *Telegram) SendMessage(ctx context.Context, chatID, text string, o SendOpts) (int64, error) {
	body := messageBody(text, o)
	body["chat_id"] = chatID
	var msg struct {
		MessageID int64 `json:"message_id"`
	}
	err := t.call(ctx, "sendMessage", body, &msg)
	return msg.MessageID, err
}

// EditMessageText replaces a message's text (and keyboard; nil removes it).
func (t *Telegram) EditMessageText(ctx context.Context, chatID string, messageID int64, text string, o SendOpts) error {
	body := messageBody(text, o)
	body["chat_id"] = chatID
	body["message_id"] = messageID
	if len(o.Keyboard) == 0 {
		body["reply_markup"] = map[string]any{"inline_keyboard": [][]Button{}}
	}
	return t.call(ctx, "editMessageText", body, nil)
}

// AnswerCallbackQuery acknowledges a button press, optionally with a toast.
func (t *Telegram) AnswerCallbackQuery(ctx context.Context, id, text string) error {
	return t.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}

// Command is one entry of the bot's command menu.
type Command struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

// SetMyCommands sets the command menu for users whose client language is
// lang ("" = default for everyone).
func (t *Telegram) SetMyCommands(ctx context.Context, cmds []Command, lang string) error {
	body := map[string]any{"commands": cmds}
	if lang != "" {
		body["language_code"] = lang
	}
	return t.call(ctx, "setMyCommands", body, nil)
}

// GetMe returns the bot's own @username (without the @).
func (t *Telegram) GetMe(ctx context.Context) (string, error) {
	var me struct {
		Username string `json:"username"`
	}
	err := t.call(ctx, "getMe", map[string]any{}, &me)
	return me.Username, err
}

// SetMenuButton makes the bot's default menu button (next to the message input)
// open the Mini App at webURL in every private chat.
func (t *Telegram) SetMenuButton(btnText, webURL string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return t.call(ctx, "setChatMenuButton", map[string]any{
		"menu_button": map[string]any{"type": "web_app", "text": btnText, "web_app": map[string]string{"url": webURL}},
	}, nil)
}

// Send delivers plain text to a chat and reports whether Telegram accepted it.
func (t *Telegram) Send(ctx context.Context, chatID, text string) error {
	_, err := t.SendMessage(ctx, chatID, text, SendOpts{})
	return err
}

// SendTo delivers plain text, logging (not returning) failures — for command replies.
func (t *Telegram) SendTo(chatID, text string) {
	t.Reply(chatID, text, SendOpts{})
}

// Reply sends a command reply with options, logging failures.
func (t *Telegram) Reply(chatID, text string, o SendOpts) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := t.SendMessage(ctx, chatID, text, o); err != nil {
		platformlog.For("tg").Warn("send failed", "err", err)
	}
}

// SendWebAppButton delivers text with a single inline button that opens the
// Mini App at webURL. Works in private chats.
func (t *Telegram) SendWebAppButton(chatID, text, btnText, webURL string) {
	t.Reply(chatID, text, SendOpts{NoPreview: true, Keyboard: Keyboard{{{Text: btnText, WebAppURL: webURL}}}})
}

// User is a Telegram account (message.from / callback_query.from).
type User struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	FirstName    string `json:"first_name"`
	LanguageCode string `json:"language_code"` // IETF tag from the client, e.g. "ru" or "pt-br"
}

// Message is one incoming text command.
type Message struct {
	ChatID string // where to reply; == From.ID in private chats
	From   User
	Cmd    string // lowercased, without @BotName, e.g. "/gr_list"
	Args   string
}

// Callback is a press of an inline button.
type Callback struct {
	ID        string // for AnswerCallbackQuery
	From      User
	ChatID    string // chat of the message carrying the button
	MessageID int64
	Data      string
}

// Update is either a Message or a Callback.
type Update struct {
	Message  *Message
	Callback *Callback
}

type rawUpdate struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		Text string `json:"text"`
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
		From User `json:"from"`
	} `json:"message"`
	CallbackQuery *struct {
		ID      string `json:"id"`
		From    User   `json:"from"`
		Data    string `json:"data"`
		Message *struct {
			MessageID int64 `json:"message_id"`
			Chat      struct {
				ID int64 `json:"id"`
			} `json:"chat"`
		} `json:"message"`
	} `json:"callback_query"`
}

func (r rawUpdate) parse() (Update, bool) {
	if m := r.Message; m != nil && m.Chat.ID != 0 && m.Text != "" {
		text := strings.TrimSpace(m.Text)
		cmd, args, _ := strings.Cut(text, " ")
		cmd = strings.ToLower(strings.TrimSpace(cmd))
		if i := strings.IndexByte(cmd, '@'); i > 0 { // strip /cmd@BotName
			cmd = cmd[:i]
		}
		return Update{Message: &Message{ChatID: strconv.FormatInt(m.Chat.ID, 10), From: m.From, Cmd: cmd, Args: strings.TrimSpace(args)}}, true
	}
	if c := r.CallbackQuery; c != nil && c.ID != "" {
		cb := &Callback{ID: c.ID, From: c.From, Data: c.Data}
		if c.Message != nil {
			cb.ChatID, cb.MessageID = strconv.FormatInt(c.Message.Chat.ID, 10), c.Message.MessageID
		}
		return Update{Callback: cb}, true
	}
	return Update{}, false
}

// Listen long-polls for messages and button presses from any chat and passes
// each to handle until ctx ends.
func (t *Telegram) Listen(ctx context.Context, handle func(Update)) {
	var offset int64
	poller := &Telegram{Token: t.Token, APIBase: t.APIBase, HTTP: &http.Client{Timeout: 40 * time.Second}}
	for ctx.Err() == nil {
		var ups []rawUpdate
		err := poller.call(ctx, "getUpdates", map[string]any{
			"timeout": 30, "offset": offset, "allowed_updates": []string{"message", "callback_query"},
		}, &ups)
		if err != nil {
			if ctx.Err() == nil {
				platformlog.For("tg").Warn("getUpdates failed", "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}
		for _, raw := range ups {
			offset = raw.UpdateID + 1
			if u, ok := raw.parse(); ok {
				handle(u)
			}
		}
	}
}
