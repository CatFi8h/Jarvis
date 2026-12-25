package store

import (
	"context"
	"encoding/json"
	"fmt"

	"jarvis-bot/internal/store/storedb"
)

// PendingNotification is a queued notification with its recipient.
type PendingNotification = storedb.ListPendingNotificationsRow

// Notifications is the notifications (outbox) repository.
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

// Pending returns up to limit pending notifications, oldest first.
func (n *Notifications) Pending(ctx context.Context, limit int) ([]PendingNotification, error) {
	return n.q.ListPendingNotifications(ctx, int32(limit))
}

// MarkSent marks a notification delivered.
func (n *Notifications) MarkSent(ctx context.Context, id int64) error {
	return n.q.MarkNotificationSent(ctx, id)
}

// MarkAttempt counts a failed delivery; after maxAttempts it becomes failed.
func (n *Notifications) MarkAttempt(ctx context.Context, id int64, maxAttempts int) error {
	return n.q.MarkNotificationAttempt(ctx, storedb.MarkNotificationAttemptParams{ID: id, MaxAttempts: int32(maxAttempts)})
}
