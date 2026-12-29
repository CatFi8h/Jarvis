package watch

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"jarvis-bot/internal/i18n"
)

// fakeProvider counts polls per target and returns scripted results.
type fakeProvider struct {
	mu    sync.Mutex
	polls map[string]int
	fail  bool
	items []SeatItem
	avail bool
}

type fakeParams struct {
	Target string `json:"target"`
}

func newFakeProvider() *fakeProvider { return &fakeProvider{polls: map[string]int{}} }

func (f *fakeProvider) Name() string { return "fake" }
func (f *fakeProvider) ValidateParams(raw json.RawMessage) (Params, error) {
	var p fakeParams
	if err := json.Unmarshal(raw, &p); err != nil || p.Target == "" {
		return nil, errors.New("bad params")
	}
	return &p, nil
}
func (f *fakeProvider) TargetKey(p Params) string { return p.(*fakeParams).Target }
func (f *fakeProvider) Poll(_ context.Context, key string) (Observation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.polls[key]++
	if f.fail {
		return Observation{}, errors.New("upstream down")
	}
	return Observation{Items: append([]SeatItem(nil), f.items...)}, nil
}
func (f *fakeProvider) Match(p Params, o Observation) MatchResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.avail {
		return MatchResult{Available: true, Summary: "available", Msg: i18n.M("gr.result.sold_out"),
			Link: "https://x.example/{lang}/book", LinkHint: "N812 17:10"}
	}
	return MatchResult{Summary: "none", Msg: i18n.M("gr.result.sold_out")}
}
func (f *fakeProvider) count(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.polls[key]
}

// fakeStore keeps watches, polls, snapshots and notifications in memory.
type fakeStore struct {
	mu        sync.Mutex
	watches   []Watch
	polls     []PollRun
	snaps     []SeatItem
	latest    map[SnapKey]int
	notes     []Notification
	results   map[int64]string
	expiredAt []time.Time
}

func newFakeStore(ws ...Watch) *fakeStore {
	return &fakeStore{watches: ws, latest: map[SnapKey]int{}, results: map[int64]string{}}
}

func (s *fakeStore) ActiveWatches(context.Context) ([]Watch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Watch(nil), s.watches...), nil
}
func (s *fakeStore) WatchByID(_ context.Context, id int64) (Watch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.watches {
		if w.ID == id {
			return w, nil
		}
	}
	return Watch{}, errors.New("not found")
}
func (s *fakeStore) ExpireBefore(_ context.Context, day time.Time) ([]Watch, error) {
	s.mu.Lock()
	s.expiredAt = append(s.expiredAt, day)
	s.mu.Unlock()
	return nil, nil
}
func (s *fakeStore) RecordPoll(_ context.Context, r PollRun) error {
	s.mu.Lock()
	s.polls = append(s.polls, r)
	s.mu.Unlock()
	return nil
}
func (s *fakeStore) LatestSnapshots(context.Context, string, string) (map[SnapKey]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[SnapKey]int{}
	for k, v := range s.latest {
		out[k] = v
	}
	return out, nil
}
func (s *fakeStore) InsertSnapshots(_ context.Context, _, _ string, _ time.Time, items []SeatItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range items {
		s.snaps = append(s.snaps, it)
		s.latest[SnapKey{it.TrainNo, it.Class}] = it.Free
	}
	return nil
}
func (s *fakeStore) update(id int64, fn func(*Watch)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.watches {
		if s.watches[i].ID == id {
			fn(&s.watches[i])
		}
	}
}
func (s *fakeStore) UpdateResult(_ context.Context, id int64, sum string, msg i18n.Msg, avail bool) error {
	s.update(id, func(w *Watch) { w.LastResult, w.LastResultMsg, w.Available = sum, msg, avail })
	return nil
}
func (s *fakeStore) SetLastAlert(_ context.Context, id int64, at time.Time) error {
	s.update(id, func(w *Watch) { w.LastAlertAt = &at })
	return nil
}
func (s *fakeStore) SetWarned(_ context.Context, id int64, v bool) error {
	s.update(id, func(w *Watch) { w.Warned = v })
	return nil
}
func (s *fakeStore) Notify(_ context.Context, n Notification) error {
	s.mu.Lock()
	s.notes = append(s.notes, n)
	s.mu.Unlock()
	return nil
}
func (s *fakeStore) kinds() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for _, n := range s.notes {
		out[n.Kind]++
	}
	return out
}

// fakeSettings returns fixed values.
type fakeSettings map[string]any

func (f fakeSettings) Duration(_ context.Context, key string, def time.Duration) time.Duration {
	if v, ok := f[key].(time.Duration); ok {
		return v
	}
	return def
}
func (f fakeSettings) Float(_ context.Context, key string, def float64) float64 {
	if v, ok := f[key].(float64); ok {
		return v
	}
	return def
}

// clock is a settable fake clock.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func fakeWatch(id, user int64, target string) Watch {
	return Watch{ID: id, UserID: user, TelegramID: user, Provider: "fake", TargetKey: target,
		Params: json.RawMessage(`{"target":"` + target + `"}`)}
}
