// Package notify delivers queued notifications (the notifications table,
// written by internal/watch) to Telegram.
//
// TEMPORARY (T04): DirectSender is a minimal loop so alerts keep flowing
// between T04 and T05. It sends pending rows oldest-first, one at a time, with
// a fixed small pause, and gives up on a row after maxAttempts. T05 replaces it
// with the real outbox sender (rate limits per chat/global, backoff, blocked
// users, inline buttons, i18n rendering).
package notify

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	platformlog "jarvis-bot/internal/platform/log"
	"jarvis-bot/internal/store"
)

const (
	pollEvery   = 2 * time.Second
	batch       = 20
	maxAttempts = 5
	sendGap     = 50 * time.Millisecond // ≈ 20 msg/s, under Telegram's global limit
)

// Sender delivers one message.
type Sender interface {
	Send(ctx context.Context, chatID, text string) error
}

// Outbox is what DirectSender needs from the notifications repository.
type Outbox interface {
	Pending(ctx context.Context, limit int) ([]store.PendingNotification, error)
	MarkSent(ctx context.Context, id int64) error
	MarkAttempt(ctx context.Context, id int64, maxAttempts int) error
}

// DirectSender is the temporary notification loop.
type DirectSender struct {
	out  Outbox
	send Sender
}

// NewDirectSender returns the temporary sender.
func NewDirectSender(out Outbox, send Sender) *DirectSender {
	return &DirectSender{out: out, send: send}
}

// Run sends pending notifications until ctx ends.
func (d *DirectSender) Run(ctx context.Context) {
	t := time.NewTicker(pollEvery)
	defer t.Stop()
	for {
		d.Flush(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Flush sends one batch of pending notifications and returns how many were sent.
func (d *DirectSender) Flush(ctx context.Context) int {
	log := platformlog.For("notify")
	rows, err := d.out.Pending(ctx, batch)
	if err != nil {
		if ctx.Err() == nil {
			log.Error("list pending notifications", "err", err)
		}
		return 0
	}
	sent := 0
	for _, n := range rows {
		if ctx.Err() != nil {
			return sent
		}
		var p struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(n.Payload, &p)
		if p.Text == "" {
			log.Warn("notification without text, dropping", "id", n.ID, "kind", n.Kind)
			_ = d.out.MarkAttempt(ctx, n.ID, 1)
			continue
		}
		sctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := d.send.Send(sctx, strconv.FormatInt(n.TelegramID, 10), p.Text)
		cancel()
		if err != nil {
			log.Warn("send notification failed", "id", n.ID, "kind", n.Kind, "attempt", n.Attempts+1, "err", err)
			if merr := d.out.MarkAttempt(ctx, n.ID, maxAttempts); merr != nil {
				log.Error("mark attempt", "id", n.ID, "err", merr)
			}
			continue
		}
		if err := d.out.MarkSent(ctx, n.ID); err != nil {
			log.Error("mark sent", "id", n.ID, "err", err)
		}
		sent++
		time.Sleep(sendGap)
	}
	return sent
}
