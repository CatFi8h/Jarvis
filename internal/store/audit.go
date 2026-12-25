package store

import (
	"context"
	"encoding/json"
	"fmt"

	"jarvis-bot/internal/store/storedb"
)

// AuditEntry is an audit_log row.
type AuditEntry = storedb.AuditLog

// Audit writes audit_log rows (who did what to which entity).
type Audit struct{ q *storedb.Queries }

// NewAudit returns an Audit repository over db.
func NewAudit(db DBTX) *Audit { return &Audit{q: storedb.New(db)} }

// Log records an action; actor nil = the system. data is JSON-encoded.
func (a *Audit) Log(ctx context.Context, actor *int64, action, entity string, data any) error {
	raw, err := json.Marshal(data)
	if err != nil || data == nil {
		raw = []byte("{}")
	}
	if err := a.q.InsertAudit(ctx, storedb.InsertAuditParams{ActorUserID: actor, Action: action, Entity: entity, Data: raw}); err != nil {
		return fmt.Errorf("audit %s: %w", action, err)
	}
	return nil
}

// Recent returns the latest entries, newest first.
func (a *Audit) Recent(ctx context.Context, limit int) ([]AuditEntry, error) {
	return a.q.ListAudit(ctx, int32(limit))
}
