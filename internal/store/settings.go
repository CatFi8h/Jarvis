package store

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"jarvis-bot/internal/store/storedb"
)

// settingsTTL bounds how stale a cached setting can be: an admin change is
// picked up within this window without a restart.
const settingsTTL = 30 * time.Second

// Settings is the app_settings repository with a small read-through cache.
type Settings struct {
	q   *storedb.Queries
	now func() time.Time

	mu    sync.Mutex
	cache map[string]cachedSetting
}

type cachedSetting struct {
	value json.RawMessage
	at    time.Time
}

// NewSettings returns a Settings repository over db.
func NewSettings(db DBTX) *Settings {
	return &Settings{q: storedb.New(db), now: time.Now, cache: map[string]cachedSetting{}}
}

// Raw returns the JSON value of key (cached up to 30 s), or ErrNotFound.
func (s *Settings) Raw(ctx context.Context, key string) (json.RawMessage, error) {
	s.mu.Lock()
	c, ok := s.cache[key]
	s.mu.Unlock()
	if ok && s.now().Sub(c.at) < settingsTTL {
		return c.value, nil
	}
	row, err := s.q.GetSetting(ctx, key)
	if err != nil {
		return nil, notFound(err)
	}
	s.mu.Lock()
	s.cache[key] = cachedSetting{value: row.Value, at: s.now()}
	s.mu.Unlock()
	return row.Value, nil
}

// Set stores v (JSON-encoded) under key and refreshes the cache.
func (s *Settings) Set(ctx context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("setting %s: %w", key, err)
	}
	row, err := s.q.SetSetting(ctx, storedb.SetSettingParams{Key: key, Value: raw})
	if err != nil {
		return fmt.Errorf("set setting %s: %w", key, err)
	}
	s.mu.Lock()
	s.cache[key] = cachedSetting{value: row.Value, at: s.now()}
	s.mu.Unlock()
	return nil
}

// GetSetting decodes setting key into T (methods can't be generic, hence a
// function). Durations are stored as strings ("60s"): use T=string and
// time.ParseDuration.
func GetSetting[T any](ctx context.Context, s *Settings, key string) (T, error) {
	var v T
	raw, err := s.Raw(ctx, key)
	if err != nil {
		return v, err
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, fmt.Errorf("setting %s: %w", key, err)
	}
	return v, nil
}
