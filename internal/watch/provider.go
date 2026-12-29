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

	"jarvis-bot/internal/i18n"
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
	// Msg is the one-line result for lists, translatable; it is stored as
	// watches.last_result_key/args, and its English rendering as last_result.
	Msg     i18n.Msg
	Summary string // English text; derived from Msg when empty
	Details any    // provider-specific (e.g. gr.MatchDetails)
	Link    string // where to act on it (e.g. the booking page), for buttons; may contain {lang}
	// LinkHint names what to pick on the Link page (e.g. "N812 17:10"); it
	// goes on the button.
	LinkHint string
	// Warning, when Key is set, is a problem the owner should hear about once
	// (e.g. "train not in the results"); cleared when the watch matches again.
	Warning i18n.Msg
}

// EnglishSummary is Summary, or Msg rendered in English.
func (m MatchResult) EnglishSummary() string {
	if m.Summary != "" || m.Msg.Key == "" {
		return m.Summary
	}
	return i18n.Render("en", m.Msg)
}

// Provider polls targets and matches watches.
type Provider interface {
	Name() string
	ValidateParams(raw json.RawMessage) (Params, error)
	TargetKey(p Params) string
	Poll(ctx context.Context, targetKey string) (Observation, error)
	Match(p Params, o Observation) MatchResult
}

// Renderer gives the translatable messages for a provider's notifications.
// Providers that don't implement it get generic ones. Label is a plain
// (language-neutral) one-line description, e.g. "#12 Tbilisi→Batumi 2027-01-15 N803".
type Renderer interface {
	AlertMsg(watchID int64, p Params, m MatchResult) i18n.Msg
	WarningMsg(watchID int64, p Params, m MatchResult) i18n.Msg
	ExpiredMsg(watchID int64, p Params) i18n.Msg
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

func (g genericRenderer) AlertMsg(id int64, _ Params, m MatchResult) i18n.Msg {
	return i18n.M("watch.alert", "provider", g.name, "id", id, "summary", m.Msg)
}
func (g genericRenderer) WarningMsg(id int64, _ Params, m MatchResult) i18n.Msg {
	return i18n.M("watch.warning", "provider", g.name, "id", id, "detail", m.Warning)
}
func (g genericRenderer) ExpiredMsg(id int64, _ Params) i18n.Msg {
	return i18n.M("watch.expired", "provider", g.name, "id", id)
}
func (g genericRenderer) Label(id int64, _ Params) string { return fmt.Sprintf("#%d %s", id, g.name) }

func renderer(p Provider) Renderer {
	if r, ok := p.(Renderer); ok {
		return r
	}
	return genericRenderer{p.Name()}
}
