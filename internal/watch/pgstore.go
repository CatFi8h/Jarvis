package watch

import (
	"context"
	"errors"
	"time"

	"jarvis-bot/internal/store"
)

// PGStore is the Postgres-backed scheduler Store.
type PGStore struct {
	watches *store.Watches
	polls   *store.Polls
	notes   *store.Notifications
}

// NewPGStore returns a Store over the repositories.
func NewPGStore(w *store.Watches, p *store.Polls, n *store.Notifications) *PGStore {
	return &PGStore{watches: w, polls: p, notes: n}
}

var _ Store = (*PGStore)(nil)

func fromRow(x store.SchedulableWatch) Watch {
	return Watch{
		ID: x.ID, UserID: x.UserID, TelegramID: x.TelegramID, Provider: x.Provider,
		TargetKey: x.TargetKey, Params: x.Params, Muted: x.EffectiveMuted,
		HeartbeatOff: x.EffectiveHeartbeatOff, Available: x.Available,
		LastResult: x.LastResultText(), LastAlertAt: x.LastAlertAt, Warned: x.WarnedNotFound,
	}
}

func (s *PGStore) ActiveWatches(ctx context.Context) ([]Watch, error) {
	rows, err := s.watches.ListSchedulable(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Watch, 0, len(rows))
	for _, r := range rows {
		out = append(out, fromRow(r))
	}
	return out, nil
}

// ErrWatchNotFound is returned by WatchByID for an unknown or inactive id.
var ErrWatchNotFound = errors.New("watch not found")

func (s *PGStore) WatchByID(ctx context.Context, id int64) (Watch, error) {
	r, err := s.watches.GetSchedulable(ctx, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && r.Status != store.StatusActive) {
		return Watch{}, ErrWatchNotFound
	}
	if err != nil {
		return Watch{}, err
	}
	return fromRow(r), nil
}

func (s *PGStore) ExpireBefore(ctx context.Context, day time.Time) ([]Watch, error) {
	ws, err := s.watches.ExpireBefore(ctx, day)
	if err != nil {
		return nil, err
	}
	out := make([]Watch, 0, len(ws))
	for _, w := range ws {
		out = append(out, fromRow(store.SchedulableWatch{Watch: w}))
	}
	return out, nil
}

func (s *PGStore) RecordPoll(ctx context.Context, r PollRun) error {
	return s.polls.Record(ctx, store.PollRun{
		Provider: r.Provider, TargetKey: r.TargetKey, StartedAt: r.StartedAt, Duration: r.Duration,
		HTTPStatus: r.HTTPStatus, OK: r.OK, Error: r.Err,
	})
}

func (s *PGStore) LatestSnapshots(ctx context.Context, provider, target string) (map[SnapKey]int, error) {
	m, err := s.polls.Latest(ctx, provider, target)
	if err != nil {
		return nil, err
	}
	out := make(map[SnapKey]int, len(m))
	for k, v := range m {
		out[SnapKey{k[0], k[1]}] = v
	}
	return out, nil
}

func (s *PGStore) InsertSnapshots(ctx context.Context, provider, target string, at time.Time, items []SeatItem) error {
	snaps := make([]store.Snapshot, 0, len(items))
	for _, it := range items {
		snaps = append(snaps, store.Snapshot{TrainNo: it.TrainNo, DepTime: it.DepTime, SeatClass: it.Class, FreeSeats: it.Free, Price: it.Price})
	}
	return s.polls.InsertSnapshots(ctx, provider, target, at, snaps)
}

func (s *PGStore) UpdateResult(ctx context.Context, id int64, summary string, available bool) error {
	return s.watches.UpdateResult(ctx, id, summary, available)
}

func (s *PGStore) SetLastAlert(ctx context.Context, id int64, at time.Time) error {
	return s.watches.SetLastAlert(ctx, id, at)
}

func (s *PGStore) SetWarned(ctx context.Context, id int64, warned bool) error {
	return s.watches.SetWarned(ctx, id, warned)
}

// Notify queues a notification; payload = {"text": …, plus Data}.
func (s *PGStore) Notify(ctx context.Context, n Notification) error {
	payload := map[string]any{"text": n.Text}
	for k, v := range n.Data {
		payload[k] = v
	}
	_, err := s.notes.Insert(ctx, n.UserID, n.WatchID, n.Kind, payload)
	return err
}

// SettingsFrom adapts the app_settings repository to Settings. Durations are
// stored as strings ("60s"); missing or bad values fall back to the default.
type SettingsFrom struct{ S *store.Settings }

func (a SettingsFrom) Duration(ctx context.Context, key string, def time.Duration) time.Duration {
	v, err := store.GetSetting[string](ctx, a.S, key)
	if err != nil {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		logger().Warn("bad duration setting", "key", key, "value", v)
		return def
	}
	return d
}

func (a SettingsFrom) Float(ctx context.Context, key string, def float64) float64 {
	v, err := store.GetSetting[float64](ctx, a.S, key)
	if err != nil {
		return def
	}
	return v
}
