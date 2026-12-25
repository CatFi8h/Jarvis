package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"jarvis-bot/internal/store/storedb"
)

// Watch statuses.
const (
	StatusActive    = "active"
	StatusPaused    = "paused"
	StatusExpired   = "expired"
	StatusCancelled = "cancelled"
)

// Watch is a watches row plus its owner's Telegram id (where alerts go).
type Watch struct {
	storedb.Watch
	TelegramID int64 `json:"telegram_id"`
}

// LastResultText is LastResult or "" when never checked.
func (w Watch) LastResultText() string { return deref(w.LastResult) }

// NewWatch is the input to Create.
type NewWatch struct {
	UserID    int64
	Provider  string
	Params    json.RawMessage
	TargetKey string
	ExpiresOn *time.Time // date; nil = never expires
}

// ImportedWatch is the input to Import (legacy JSON state).
type ImportedWatch struct {
	NewWatch
	CreatedAt      time.Time
	LastAlertAt    *time.Time
	WarnedNotFound bool
}

// Watches is the watches repository. Every method that takes a userID only
// ever sees or changes that user's rows.
type Watches struct{ q *storedb.Queries }

// NewWatches returns a Watches repository over db.
func NewWatches(db DBTX) *Watches { return &Watches{q: storedb.New(db)} }

// Create inserts an active watch and returns it.
func (r *Watches) Create(ctx context.Context, nw NewWatch) (Watch, error) {
	w, err := r.q.CreateWatch(ctx, storedb.CreateWatchParams{
		UserID: nw.UserID, Provider: nw.Provider, Params: nw.Params,
		TargetKey: nw.TargetKey, ExpiresOn: nw.ExpiresOn,
	})
	if err != nil {
		return Watch{}, fmt.Errorf("create watch: %w", err)
	}
	return r.Get(ctx, nw.UserID, w.ID)
}

// Import inserts a watch from legacy JSON, keeping its timestamps.
func (r *Watches) Import(ctx context.Context, iw ImportedWatch) (Watch, error) {
	w, err := r.q.ImportWatch(ctx, storedb.ImportWatchParams{
		UserID: iw.UserID, Provider: iw.Provider, Params: iw.Params,
		TargetKey: iw.TargetKey, ExpiresOn: iw.ExpiresOn, CreatedAt: iw.CreatedAt,
		LastAlertAt: iw.LastAlertAt, WarnedNotFound: iw.WarnedNotFound,
	})
	if err != nil {
		return Watch{}, fmt.Errorf("import watch: %w", err)
	}
	return r.Get(ctx, iw.UserID, w.ID)
}

// Get returns one of the user's watches (any status). Another user's id is
// ErrNotFound.
func (r *Watches) Get(ctx context.Context, userID, id int64) (Watch, error) {
	row, err := r.q.GetWatch(ctx, storedb.GetWatchParams{UserID: userID, ID: id})
	if err != nil {
		return Watch{}, notFound(err)
	}
	return Watch{row.Watch, row.TelegramID}, nil
}

// ListActiveByUser returns the user's active watches for provider, by id.
func (r *Watches) ListActiveByUser(ctx context.Context, userID int64, provider string) ([]Watch, error) {
	rows, err := r.q.ListActiveWatchesByUser(ctx, storedb.ListActiveWatchesByUserParams{UserID: userID, Provider: provider})
	if err != nil {
		return nil, fmt.Errorf("list watches: %w", err)
	}
	out := make([]Watch, 0, len(rows))
	for _, r := range rows {
		out = append(out, Watch{r.Watch, r.TelegramID})
	}
	return out, nil
}

// CountAllActive counts the user's active watches over all providers (quotas).
func (r *Watches) CountAllActive(ctx context.Context, userID int64) (int, error) {
	n, err := r.q.CountAllActiveWatchesByUser(ctx, userID)
	return int(n), err
}

// CountActiveByUser counts the user's active watches for provider.
func (r *Watches) CountActiveByUser(ctx context.Context, userID int64, provider string) (int, error) {
	n, err := r.q.CountActiveWatchesByUser(ctx, storedb.CountActiveWatchesByUserParams{UserID: userID, Provider: provider})
	return int(n), err
}

// ListActive returns every active watch for provider, by id.
func (r *Watches) ListActive(ctx context.Context, provider string) ([]Watch, error) {
	rows, err := r.q.ListActiveWatches(ctx, provider)
	if err != nil {
		return nil, fmt.Errorf("list active watches: %w", err)
	}
	out := make([]Watch, 0, len(rows))
	for _, r := range rows {
		out = append(out, Watch{r.Watch, r.TelegramID})
	}
	return out, nil
}

// FindActiveByParams returns the user's active watch with exactly these
// params (jsonb equality), or ErrNotFound.
func (r *Watches) FindActiveByParams(ctx context.Context, userID int64, provider string, params json.RawMessage) (Watch, error) {
	row, err := r.q.FindActiveWatchByParams(ctx, storedb.FindActiveWatchByParamsParams{
		UserID: userID, Provider: provider, Params: params,
	})
	if err != nil {
		return Watch{}, notFound(err)
	}
	return Watch{row.Watch, row.TelegramID}, nil
}

// Cancel cancels one of the user's active watches; false if there was none.
func (r *Watches) Cancel(ctx context.Context, userID, id int64) (bool, error) {
	_, err := r.q.CancelWatch(ctx, storedb.CancelWatchParams{UserID: userID, ID: id})
	if err = notFound(err); err == ErrNotFound {
		return false, nil
	}
	return err == nil, err
}

// CancelAll cancels all the user's active watches for provider.
func (r *Watches) CancelAll(ctx context.Context, userID int64, provider string) (int, error) {
	n, err := r.q.CancelAllWatches(ctx, storedb.CancelAllWatchesParams{UserID: userID, Provider: provider})
	return int(n), err
}

// ExpireBefore marks active watches whose date is before day as expired and
// returns them (so owners can be told).
func (r *Watches) ExpireBefore(ctx context.Context, day time.Time) ([]Watch, error) {
	ids, err := r.q.ExpireWatchesBefore(ctx, day)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	rows, err := r.q.ListWatchesByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Watch, 0, len(rows))
	for _, r := range rows {
		out = append(out, Watch{r.Watch, r.TelegramID})
	}
	return out, nil
}

// UpdateResult stores the latest poll outcome: English text plus, when key is
// set, the translatable message (key + JSON-encodable args).
func (r *Watches) UpdateResult(ctx context.Context, id int64, lastResult, key string, args any, available bool) error {
	var rawArgs json.RawMessage
	if key != "" && args != nil {
		b, err := json.Marshal(args)
		if err != nil {
			return fmt.Errorf("result args: %w", err)
		}
		rawArgs = b
	}
	return r.q.UpdateWatchResult(ctx, storedb.UpdateWatchResultParams{
		ID: id, LastResult: nilIfEmpty(lastResult), LastResultKey: nilIfEmpty(key), LastResultArgs: rawArgs, Available: available,
	})
}

// SetLastAlert records when the owner was last alerted.
func (r *Watches) SetLastAlert(ctx context.Context, id int64, at time.Time) error {
	return r.q.SetWatchLastAlert(ctx, storedb.SetWatchLastAlertParams{ID: id, LastAlertAt: &at})
}

// SetWarned records whether the one-time "not found" warning was sent.
func (r *Watches) SetWarned(ctx context.Context, id int64, warned bool) error {
	return r.q.SetWatchWarned(ctx, storedb.SetWatchWarnedParams{ID: id, Warned: warned})
}

// SetMuted mutes/unmutes one of the user's watches; false if not theirs.
func (r *Watches) SetMuted(ctx context.Context, userID, id int64, muted bool) (bool, error) {
	n, err := r.q.SetWatchMuted(ctx, storedb.SetWatchMutedParams{UserID: userID, ID: id, Muted: muted})
	return n > 0, err
}

// SetHeartbeatOff toggles heartbeats for one of the user's watches.
func (r *Watches) SetHeartbeatOff(ctx context.Context, userID, id int64, off bool) (bool, error) {
	n, err := r.q.SetWatchHeartbeatOff(ctx, storedb.SetWatchHeartbeatOffParams{UserID: userID, ID: id, HeartbeatOff: off})
	return n > 0, err
}

// SchedulableWatch is an active watch with effective notification flags (the
// watch's own plus the owner's provider-level preferences).
type SchedulableWatch struct {
	Watch
	EffectiveMuted        bool
	EffectiveHeartbeatOff bool
}

// ListSchedulable returns every active watch for the scheduler.
func (r *Watches) ListSchedulable(ctx context.Context) ([]SchedulableWatch, error) {
	rows, err := r.q.ListSchedulableWatches(ctx)
	if err != nil {
		return nil, fmt.Errorf("list schedulable: %w", err)
	}
	out := make([]SchedulableWatch, 0, len(rows))
	for _, x := range rows {
		out = append(out, SchedulableWatch{Watch{x.Watch, x.TelegramID}, x.EffectiveMuted, x.EffectiveHeartbeatOff})
	}
	return out, nil
}

// GetSchedulable returns one watch by id (any owner — internal use only, never
// with an id from a request without checking ownership first).
func (r *Watches) GetSchedulable(ctx context.Context, id int64) (SchedulableWatch, error) {
	x, err := r.q.GetSchedulableWatch(ctx, id)
	if err != nil {
		return SchedulableWatch{}, notFound(err)
	}
	return SchedulableWatch{Watch{x.Watch, x.TelegramID}, x.EffectiveMuted, x.EffectiveHeartbeatOff}, nil
}
