package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"jarvis-bot/internal/store/storedb"
)

// Notifications is the notifications (outbox) repository: inserts.
type Notifications struct{ q *storedb.Queries }

// NewNotifications returns a Notifications repository over db.
func NewNotifications(db DBTX) *Notifications { return &Notifications{q: storedb.New(db)} }

// Insert queues a notification; payload is JSON-encoded.
func (n *Notifications) Insert(ctx context.Context, userID int64, watchID *int64, kind string, payload any) (int64, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("notification payload: %w", err)
	}
	id, err := n.q.InsertNotification(ctx, storedb.InsertNotificationParams{UserID: userID, WatchID: watchID, Kind: kind, Payload: raw})
	if err != nil {
		return 0, fmt.Errorf("insert notification: %w", err)
	}
	return id, nil
}

// CountByStatus counts notifications in a status (tests, admin).
func (n *Notifications) CountByStatus(ctx context.Context, status string) (int, error) {
	c, err := n.q.CountNotificationsByStatus(ctx, status)
	return int(c), err
}

// PendingNotification is a claimed notification with its recipient.
type PendingNotification = storedb.ClaimDueNotificationsRow

// OutcomeKind is what happened to one claimed notification.
type OutcomeKind int

// Outcomes of a send attempt.
const (
	Sent    OutcomeKind = iota // delivered
	Retry                      // attempt failed; count it, retry at At (failed after MaxAttempts)
	Defer                      // not attempted (rate limit); retry at At, attempts unchanged
	Fail                       // permanent failure
	Blocked                    // the user blocked the bot: fail it, mark the user, pause their watches
)

// Outcome is the handler's verdict for one notification.
type Outcome struct {
	Kind OutcomeKind
	At   time.Time // for Retry / Defer
}

// TxBeginner starts transactions (a *pgxpool.Pool).
type TxBeginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Outbox claims due notifications and records send outcomes.
type Outbox struct {
	db          TxBeginner
	MaxAttempts int
}

// NewOutbox returns an Outbox over a pool.
func NewOutbox(db TxBeginner) *Outbox { return &Outbox{db: db, MaxAttempts: 5} }

// Process claims up to limit due pending rows (FOR UPDATE SKIP LOCKED, so
// concurrent senders never double-send), calls handle for each in order and
// applies its outcome, all in one transaction. It returns how many were sent.
func (o *Outbox) Process(ctx context.Context, limit int, handle func(context.Context, PendingNotification) Outcome) (int, error) {
	tx, err := o.db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("outbox begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	q := storedb.New(tx)
	rows, err := q.ClaimDueNotifications(ctx, int32(limit))
	if err != nil {
		return 0, fmt.Errorf("claim notifications: %w", err)
	}
	sent := 0
	blocked := map[int64]bool{}
	for _, n := range rows {
		if blocked[n.UserID] { // already failed with the rest of the user's rows
			continue
		}
		out := handle(ctx, n)
		// Use a fresh context for bookkeeping so a shutdown mid-batch still
		// records what was already sent.
		bctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		switch out.Kind {
		case Sent:
			err = q.MarkNotificationSent(bctx, n.ID)
			sent++
		case Retry:
			err = q.RetryNotification(bctx, storedb.RetryNotificationParams{ID: n.ID, NextAttemptAt: out.At, MaxAttempts: int32(o.MaxAttempts)})
		case Defer:
			err = q.DeferNotification(bctx, storedb.DeferNotificationParams{ID: n.ID, NextAttemptAt: out.At})
		case Fail:
			err = q.FailNotification(bctx, n.ID)
		case Blocked:
			blocked[n.UserID] = true
			err = q.FailNotification(bctx, n.ID)
			if err == nil {
				err = q.MarkBlockedBot(bctx, n.UserID)
			}
			if err == nil {
				_, err = q.PauseUserWatches(bctx, n.UserID)
			}
			if err == nil {
				_, err = q.FailUserPendingNotifications(bctx, n.UserID)
			}
		}
		cancel()
		if err != nil {
			return sent, fmt.Errorf("record outcome for notification %d: %w", n.ID, err)
		}
	}
	if err := tx.Commit(context.Background()); err != nil {
		return 0, fmt.Errorf("outbox commit: %w", err)
	}
	return sent, nil
}
