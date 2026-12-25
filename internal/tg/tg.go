// Package tg is a tiny Telegram Bot API client: send messages and long-poll for
// commands. One bot token allows exactly one getUpdates listener, so the whole
// process shares a single Telegram value and a single Listen loop.
package tg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	platformlog "jarvis-bot/internal/platform/log"
)

type Telegram struct {
	Token string
	HTTP  *http.Client
}

// SendTo delivers text to a single chat, logging (not returning) failures —
// for command replies.
func (t *Telegram) SendTo(chatID, text string) {
	if err := t.Send(context.Background(), chatID, text); err != nil {
		platformlog.For("tg").Warn("send failed", "err", err)
	}
}

// APIError is an unsuccessful Bot API answer.
type APIError struct {
	Code        int // HTTP status / error_code, e.g. 403 when the user blocked the bot
	Description string
}

func (e *APIError) Error() string { return fmt.Sprintf("telegram: %d %s", e.Code, e.Description) }

// Send delivers text to a single chat and reports whether Telegram accepted it.
func (t *Telegram) Send(ctx context.Context, chatID, text string) error {
	body, _ := json.Marshal(map[string]any{
		"chat_id": chatID, "text": text, "disable_web_page_preview": false,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://api.telegram.org/bot"+t.Token+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.HTTP.Do(req)
	if err != nil {
		// The URL contains the token; report only the transport failure.
		var ue *url.Error
		if errors.As(err, &ue) {
			return fmt.Errorf("telegram: %w", ue.Err)
		}
		return fmt.Errorf("telegram: request failed")
	}
	defer resp.Body.Close()
	var out struct {
		OK          bool   `json:"ok"`
		ErrorCode   int    `json:"error_code"`
		Description string `json:"description"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if !out.OK {
		code := out.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		return &APIError{Code: code, Description: out.Description}
	}
	return nil
}

// SendWebAppButton delivers text with a single inline button that opens the
// Mini App at webURL. Works in private chats.
func (t *Telegram) SendWebAppButton(chatID, text, btnText, webURL string) {
	body, _ := json.Marshal(map[string]any{
		"chat_id": chatID, "text": text, "disable_web_page_preview": true,
		"reply_markup": map[string]any{
			"inline_keyboard": [][]map[string]any{{{
				"text": btnText, "web_app": map[string]string{"url": webURL},
			}}},
		},
	})
	resp, err := t.HTTP.Post("https://api.telegram.org/bot"+t.Token+"/sendMessage",
		"application/json", bytes.NewReader(body))
	if err != nil {
		platformlog.For("tg").Warn("send failed", "err", "request failed")
		return
	}
	resp.Body.Close()
}

// SetMenuButton makes the bot's default menu button (next to the message input)
// open the Mini App at webURL in every private chat.
func (t *Telegram) SetMenuButton(btnText, webURL string) error {
	body, _ := json.Marshal(map[string]any{
		"menu_button": map[string]any{
			"type": "web_app", "text": btnText,
			"web_app": map[string]string{"url": webURL},
		},
	})
	resp, err := t.HTTP.Post("https://api.telegram.org/bot"+t.Token+"/setChatMenuButton",
		"application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var out struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out) // bad body → out.OK false → error below
	if !out.OK {
		return fmt.Errorf("setChatMenuButton: %s", out.Description)
	}
	return nil
}

// Broadcast delivers text to a list of chats.
func (t *Telegram) Broadcast(chatIDs []string, text string) {
	for _, id := range chatIDs {
		t.SendTo(id, text)
	}
}

type tgUpdate struct {
	UpdateID int64 `json:"update_id"`
	Message  struct {
		Text string `json:"text"`
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
		From User `json:"from"`
	} `json:"message"`
}

// User is the Telegram account that sent a message (message.from).
type User struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	FirstName    string `json:"first_name"`
	LanguageCode string `json:"language_code"` // IETF tag from the client, e.g. "ru" or "pt-br"
}

// Message is one incoming command.
type Message struct {
	ChatID string // where to reply; == From.ID in private chats
	From   User
	Cmd    string // lowercased, without @BotName, e.g. "/gr_list"
	Args   string
}

// Listen long-polls for messages from ANY chat, splitting each into a lowercased
// command and its argument string, and dispatches via onCommand until ctx ends.
func (t *Telegram) Listen(ctx context.Context, onCommand func(Message)) {
	var offset int64
	client := &http.Client{Timeout: 40 * time.Second}
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		u := fmt.Sprintf("https://api.telegram.org/bot%s/getUpdates?timeout=30&offset=%d", t.Token, offset)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return
		}
		resp, err := client.Do(req) // ctx cancel aborts the long poll at shutdown
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}
		var payload struct {
			OK     bool       `json:"ok"`
			Result []tgUpdate `json:"result"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&payload) // bad body → no updates this round
		resp.Body.Close()
		for _, up := range payload.Result {
			offset = up.UpdateID + 1
			if up.Message.Chat.ID == 0 || up.Message.Text == "" {
				continue
			}
			chatID := strconv.FormatInt(up.Message.Chat.ID, 10)
			text := strings.TrimSpace(up.Message.Text)
			cmd, args, _ := strings.Cut(text, " ")
			cmd = strings.ToLower(strings.TrimSpace(cmd))
			if i := strings.IndexByte(cmd, '@'); i > 0 { // strip /cmd@BotName
				cmd = cmd[:i]
			}
			onCommand(Message{ChatID: chatID, From: up.Message.From, Cmd: cmd, Args: strings.TrimSpace(args)})
		}
	}
}
