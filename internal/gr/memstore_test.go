package gr

import (
	"context"
	"sort"
	"sync"
	"time"
)

// memStore is an in-memory Store for tests (same semantics as DBStore, no
// Postgres): searches are scoped per chat, cancelled/expired ones disappear.
type memStore struct {
	mu     sync.Mutex
	nextID int64
	list   []*Search
	prefs  map[string]*Prefs
}

func newMemStore() *memStore { return &memStore{nextID: 1, prefs: map[string]*Prefs{}} }

var _ Store = (*memStore)(nil)

func (m *memStore) AddSearch(_ context.Context, s Search) (Search, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.ID = m.nextID
	m.nextID++
	s.CreatedAt = time.Now()
	cp := s
	m.list = append(m.list, &cp)
	return s, nil
}

func (m *memStore) CancelSearch(_ context.Context, chatID string, id int64) (Search, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, s := range m.list {
		if s.ID == id && s.ChatID == chatID {
			out := *s
			m.list = append(m.list[:i], m.list[i+1:]...)
			return out, true, nil
		}
	}
	return Search{}, false, nil
}

func (m *memStore) CancelAllSearches(_ context.Context, chatID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept, n := m.list[:0], 0
	for _, s := range m.list {
		if s.ChatID == chatID {
			n++
			continue
		}
		kept = append(kept, s)
	}
	m.list = kept
	return n, nil
}

func (m *memStore) ExpireBefore(_ context.Context, date string) ([]Search, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var exp []Search
	kept := m.list[:0]
	for _, s := range m.list {
		if s.Date < date {
			exp = append(exp, *s)
			continue
		}
		kept = append(kept, s)
	}
	m.list = kept
	return exp, nil
}

func (m *memStore) filter(keep func(*Search) bool) []Search {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Search
	for _, s := range m.list {
		if keep(s) {
			out = append(out, *s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (m *memStore) ActiveSearches(context.Context) ([]Search, error) {
	return m.filter(func(*Search) bool { return true }), nil
}

func (m *memStore) ChatSearches(_ context.Context, chatID string) ([]Search, error) {
	return m.filter(func(s *Search) bool { return s.ChatID == chatID }), nil
}

func (m *memStore) update(id int64, fn func(*Search)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.list {
		if s.ID == id {
			fn(s)
		}
	}
}

func (m *memStore) SetResult(_ context.Context, id int64, last string, avail bool) error {
	m.update(id, func(s *Search) { s.LastResult, s.Available = last, avail })
	return nil
}

func (m *memStore) SetLastAlert(_ context.Context, id int64, at time.Time) error {
	m.update(id, func(s *Search) { s.LastAlert = at })
	return nil
}

func (m *memStore) SetWarned(_ context.Context, id int64, w bool) error {
	m.update(id, func(s *Search) { s.Warned = w })
	return nil
}

func (m *memStore) pref(chatID string) *Prefs {
	p, ok := m.prefs[chatID]
	if !ok {
		p = &Prefs{}
		m.prefs[chatID] = p
	}
	return p
}

func (m *memStore) Prefs(_ context.Context, chatID string) (Prefs, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return *m.pref(chatID), nil
}

func (m *memStore) Subscribe(_ context.Context, chatID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.pref(chatID)
	p.Subscribed, p.Muted = true, false
	return nil
}

func (m *memStore) SetMuted(_ context.Context, chatID string, muted bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pref(chatID).Muted = muted
	return nil
}

func (m *memStore) SetHeartbeatOff(_ context.Context, chatID string, off bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pref(chatID).HeartbeatOff = off
	return nil
}

func (m *memStore) Targets(_ context.Context, wantAlert bool) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for id, p := range m.prefs {
		if p.Subscribed && ((wantAlert && !p.Muted) || (!wantAlert && !p.HeartbeatOff)) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out, nil
}
