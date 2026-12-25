// Package watch is the generic watch framework: providers (gr, nike, …) know
// how to poll one *target* and match a watch's params against what they saw;
// the Scheduler decides when to poll, deduplicates targets across users, stays
// polite to upstream sites (rate limit, jitter, backoff, circuit breaker),
// records every poll and seat change, and turns matches into notification
// rows. Sending those notifications is someone else's job (internal/notify).
//
// The unit of polling is the target, not the watch: every active watch with the
// same (provider, target_key) is served by one request per interval, so load on
// gr.com.ge grows with unique route+date pairs, not with users.
package watch

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

// Params is a provider's parsed watches.params (a pointer to its own struct).
type Params any

// SeatItem is one (train, class) availability in an observation; the scheduler
// diffs these into seat_snapshots.
type SeatItem struct {
	TrainNo string
	DepTime string // HH:MM
	Class   string
	Free    int
	Price   *float64
}

// Observation is what one poll of a target returned.
type Observation struct {
	At    time.Time
	Items []SeatItem
	Raw   any // provider-specific parsed response, for Match
}

// MatchResult is a watch evaluated against an observation.
type MatchResult struct {
	Available bool
	Summary   string // one line for lists; stored as watches.last_result
	Details   any    // provider-specific (e.g. gr.MatchDetails)
	// Warning, when set, is a problem the owner should hear about once (e.g.
	// "train not in the results"); cleared when the watch matches again.
	Warning string
}

// Provider polls targets and matches watches.
type Provider interface {
	Name() string
	ValidateParams(raw json.RawMessage) (Params, error)
	TargetKey(p Params) string
	Poll(ctx context.Context, targetKey string) (Observation, error)
	Match(p Params, o Observation) MatchResult
}

// Renderer gives user-facing texts for a provider's notifications. Providers
// that don't implement it get generic texts.
type Renderer interface {
	AlertText(watchID int64, p Params, m MatchResult) string
	WarningText(watchID int64, p Params, m MatchResult) string
	ExpiredText(watchID int64, p Params) string
	Label(watchID int64, p Params) string
}

// HTTPStatuser is implemented by poll errors that carry an upstream HTTP status
// (recorded in poll_runs.http_status).
type HTTPStatuser interface{ HTTPStatus() int }

// Registry holds the enabled providers.
type Registry struct{ m map[string]Provider }

// NewRegistry returns a registry of providers.
func NewRegistry(ps ...Provider) *Registry {
	r := &Registry{m: map[string]Provider{}}
	for _, p := range ps {
		r.m[p.Name()] = p
	}
	return r
}

// Get returns a provider by name.
func (r *Registry) Get(name string) (Provider, bool) { p, ok := r.m[name]; return p, ok }

// Names lists provider names, sorted.
func (r *Registry) Names() []string {
	out := make([]string, 0, len(r.m))
	for n := range r.m {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

type genericRenderer struct{ name string }

func (g genericRenderer) AlertText(id int64, _ Params, m MatchResult) string {
	return fmt.Sprintf("✅ %s watch #%d: %s", g.name, id, m.Summary)
}
func (g genericRenderer) WarningText(id int64, _ Params, m MatchResult) string {
	return fmt.Sprintf("⚠️ %s watch #%d: %s", g.name, id, m.Warning)
}
func (g genericRenderer) ExpiredText(id int64, _ Params) string {
	return fmt.Sprintf("🗓 %s watch #%d expired.", g.name, id)
}
func (g genericRenderer) Label(id int64, _ Params) string { return fmt.Sprintf("#%d %s", id, g.name) }

func renderer(p Provider) Renderer {
	if r, ok := p.(Renderer); ok {
		return r
	}
	return genericRenderer{p.Name()}
}
