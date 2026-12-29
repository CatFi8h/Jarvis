// Package notify delivers queued notifications (the notifications table,
// written by internal/watch) to Telegram.
//
// Sender claims due pending rows in batches (FOR UPDATE SKIP LOCKED, see
// store.Outbox) and sends them politely:
//   - at most 25 msg/s overall and 1 msg/s per chat (Telegram's limits); a row
//     whose chat isn't ready is deferred, not waited on, so one busy chat
//     doesn't stall the others;
//   - 429 → the whole sender pauses for retry_after and the row is deferred
//     (not counted as an attempt);
//   - 5xx / network errors → retry with exponential backoff, failed after 5
//     attempts;
//   - 403 (bot blocked) → the user gets blocked_bot_at, their watches are
//     paused and their pending notifications dropped;
//   - other 4xx → failed (retrying won't help).
//
// Each message is rendered from its kind + payload in the recipient's
// language; alerts get buttons (Book / Stop / Open app).
package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"jarvis-bot/internal/i18n"
	platformlog "jarvis-bot/internal/platform/log"
	"jarvis-bot/internal/store"
	"jarvis-bot/internal/tg"
	"jarvis-bot/internal/watch"
)

// Limits.
const (
	GlobalRate   = 25.0        // messages per second, all chats
	PerChatGap   = time.Second // min gap between two messages to one chat
	batchSize    = 50
	pollEvery    = time.Second
	maxBackoff   = 5 * time.Minute
	defaultRetry = time.Second // 429 without retry_after
)

// Telegram is what the sender needs from the Bot API client.
type Telegram interface {
	SendMessage(ctx context.Context, chatID, text string, o tg.SendOpts) (int64, error)
}

// Outbox claims notifications and records outcomes (store.Outbox).
type Outbox interface {
	Process(ctx context.Context, limit int, handle func(context.Context, store.PendingNotification) store.Outcome) (int, error)
}

// Sender is the outbox sender.
type Sender struct {
	out    Outbox
	tg     Telegram
	appURL func() string // Mini App URL for the "Open app" button ("" = none)
	now    func() time.Time

	mu          sync.Mutex
	lastSent    map[int64]time.Time // per chat
	nextGlobal  time.Time
	pausedUntil time.Time
}

// New returns a sender. appURL may be nil.
func New(out Outbox, t Telegram, appURL func() string) *Sender {
	if appURL == nil {
		appURL = func() string { return "" }
	}
	return &Sender{out: out, tg: t, appURL: appURL, now: time.Now, lastSent: map[int64]time.Time{}}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Run sends until ctx ends.
func (s *Sender) Run(ctx context.Context) {
	t := time.NewTicker(pollEvery)
	defer t.Stop()
	for {
		// Keep draining while batches come back full.
		for ctx.Err() == nil {
			n, err := s.out.Process(ctx, batchSize, s.handle)
			if err != nil {
				if ctx.Err() == nil {
					platformlog.For("notify").Error("outbox", "err", err)
				}
				break
			}
			if n < batchSize/2 {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Flush processes one batch and returns how many were sent.
func (s *Sender) Flush(ctx context.Context) (int, error) {
	return s.out.Process(ctx, batchSize, s.handle)
}

func (s *Sender) handle(ctx context.Context, n store.PendingNotification) store.Outcome {
	log := platformlog.For("notify")
	now := s.now()
	s.mu.Lock()
	if now.Before(s.pausedUntil) {
		at := s.pausedUntil
		s.mu.Unlock()
		return store.Outcome{Kind: store.Defer, At: at}
	}
	if last, ok := s.lastSent[n.TelegramID]; ok && now.Sub(last) < PerChatGap {
		s.mu.Unlock()
		return store.Outcome{Kind: store.Defer, At: last.Add(PerChatGap)}
	}
	wait := s.nextGlobal.Sub(now)
	s.mu.Unlock()
	if err := sleepCtx(ctx, wait); err != nil {
		return store.Outcome{Kind: store.Defer, At: now}
	}

	text, opts := s.render(n)
	if text == "" {
		log.Warn("notification has no message, dropping", "id", n.ID, "kind", n.Kind)
		return store.Outcome{Kind: store.Fail}
	}
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	_, err := s.tg.SendMessage(sctx, strconv.FormatInt(n.TelegramID, 10), text, opts)
	cancel()

	now = s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextGlobal = now.Add(time.Duration(float64(time.Second) / GlobalRate))
	if err == nil {
		s.lastSent[n.TelegramID] = now
		return store.Outcome{Kind: store.Sent}
	}
	var api *tg.APIError
	switch {
	case errors.As(err, &api) && api.Code == http.StatusTooManyRequests:
		d := api.RetryAfter
		if d <= 0 {
			d = defaultRetry
		}
		s.pausedUntil = now.Add(d)
		log.Warn("telegram rate limit, pausing", "retry_after", d.String())
		return store.Outcome{Kind: store.Defer, At: s.pausedUntil}
	case errors.As(err, &api) && api.Blocked():
		log.Info("user blocked the bot; pausing their watches", "user_id", n.UserID)
		return store.Outcome{Kind: store.Blocked}
	case errors.As(err, &api) && api.Code >= 400 && api.Code < 500:
		log.Warn("notification rejected", "id", n.ID, "kind", n.Kind, "err", err)
		return store.Outcome{Kind: store.Fail}
	default: // 5xx, network
		d := backoff(int(n.Attempts))
		log.Warn("send failed, will retry", "id", n.ID, "attempt", n.Attempts+1, "in", d.String(), "err", err)
		return store.Outcome{Kind: store.Retry, At: now.Add(d)}
	}
}

// backoff after the n-th failed attempt: 2 s, 4 s, 8 s, … capped at 5 min.
func backoff(n int) time.Duration {
	d := 2 * time.Second
	for i := 0; i < n && d < maxBackoff; i++ {
		d *= 2
	}
	if d > maxBackoff {
		d = maxBackoff
	}
	return d
}

// render builds the message text (HTML) and buttons in the user's language.
func (s *Sender) render(n store.PendingNotification) (string, tg.SendOpts) {
	var p struct {
		watch.Payload
		Text string `json:"text"` // rows queued before i18n (T04)
	}
	_ = json.Unmarshal(n.Payload, &p)
	lang := i18n.Lang(n.Lang)
	opts := tg.SendOpts{HTML: true, NoPreview: true}
	var text string
	switch {
	case p.Msg.Key != "":
		text = i18n.RenderHTML(lang, p.Msg)
	case p.Text != "":
		text = tg.Escape(p.Text)
	default:
		return "", opts
	}
	if n.Kind == watch.KindAlert {
		var row []tg.Button
		if p.Link != "" {
			label := i18n.T(lang, "btn.book")
			if p.LinkHint != "" {
				label = i18n.T(lang, "btn.book_train", "train", p.LinkHint)
			}
			row = append(row, tg.Button{Text: label, URL: watch.LocalizeLink(p.Link, string(lang))})
		}
		if n.WatchID != nil {
			row = append(row, tg.Button{Text: i18n.T(lang, "btn.stop"), CallbackData: StopData(*n.WatchID)})
		}
		if len(row) > 0 {
			opts.Keyboard = append(opts.Keyboard, row)
		}
		if u := s.appURL(); u != "" {
			opts.Keyboard = append(opts.Keyboard, []tg.Button{{Text: i18n.T(lang, "btn.app"), WebAppURL: u}})
		}
	}
	return text, opts
}

// StopData is the callback data of an alert's Stop button.
func StopData(watchID int64) string { return "stop:" + strconv.FormatInt(watchID, 10) }
