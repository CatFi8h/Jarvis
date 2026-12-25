package gr

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"jarvis-bot/internal/watch"
)

// Params are a gr watch's watches.params. JSON keys are stable: existing rows
// depend on them.
type Params struct {
	From    string `json:"from"` // ticket-search station code, 56014 / 57151
	To      string `json:"to"`
	Date    string `json:"date"`               // YYYY-MM-DD (Tbilisi business date)
	DepTime string `json:"dep_time,omitempty"` // HH:MM
	TrainNo string `json:"train_no,omitempty"` // e.g. "803"
}

// Target describes what the watch matches on, e.g. "N803 @ 08:00".
func (p *Params) Target() string {
	var parts []string
	if p.TrainNo != "" {
		parts = append(parts, "N"+p.TrainNo)
	}
	if p.DepTime != "" {
		parts = append(parts, "@ "+p.DepTime)
	}
	if len(parts) == 0 {
		return "any train"
	}
	return strings.Join(parts, " ")
}

// Label is the one-line description used in lists: "#12 Tbilisi→Batumi 2027-01-15 N803 @ 08:00".
func (p *Params) Label(watchID int64) string {
	return fmt.Sprintf("#%d %s %s %s", watchID, RouteLabel(p.From, p.To), p.Date, p.Target())
}

// MatchDetails is MatchResult.Details for gr.
type MatchDetails struct {
	Found      bool   // the watched train is in the results
	TrainNo    int    // matched ride number
	DepTime    string // HH:MM at the searched station
	DepStation string
	ArrStation string
	Total      int    // free seats over all classes
	Breakdown  string // "Economy: 3 @ 35 GEL, …"
	Diag       string // why it wasn't found
	BookURL    string
}

// Provider implements watch.Provider for gr.com.ge.
type Provider struct {
	cfg    *Config
	client *http.Client
}

// New returns the gr provider.
func New(cfg Config) *Provider {
	return &Provider{cfg: &cfg, client: &http.Client{Timeout: 30 * time.Second}}
}

var (
	_ watch.Provider = (*Provider)(nil)
	_ watch.Renderer = (*Provider)(nil)
)

func (p *Provider) Name() string { return Name }

// BookURL is the gr.com.ge search page for a route+date with the configured
// passengers.
func (p *Provider) BookURL(from, to, date string) string { return bookURL(p.cfg, from, to, date) }

func (p *Provider) ValidateParams(raw json.RawMessage) (watch.Params, error) {
	var pr Params
	if err := json.Unmarshal(raw, &pr); err != nil {
		return nil, fmt.Errorf("gr params: %w", err)
	}
	switch {
	case pr.From == "" || pr.To == "" || pr.From == pr.To:
		return nil, fmt.Errorf("gr params: bad route %q→%q", pr.From, pr.To)
	case !dateRe.MatchString(pr.Date) || len(pr.Date) != 10:
		return nil, fmt.Errorf("gr params: bad date %q", pr.Date)
	case pr.DepTime == "" && pr.TrainNo == "":
		return nil, fmt.Errorf("gr params: need dep_time and/or train_no")
	}
	return &pr, nil
}

// TargetKey: one ticket-search request per route+date serves every watch on it.
func (p *Provider) TargetKey(wp watch.Params) string {
	pr := wp.(*Params)
	return TargetKey(pr.From, pr.To, pr.Date)
}

// TargetKey builds "56014-57151-2027-01-15".
func TargetKey(from, to, date string) string { return from + "-" + to + "-" + date }

func parseTargetKey(key string) (from, to, date string, err error) {
	parts := strings.SplitN(key, "-", 3)
	if len(parts) != 3 {
		return "", "", "", fmt.Errorf("bad gr target key %q", key)
	}
	return parts[0], parts[1], parts[2], nil
}

func (p *Provider) fetchRides(ctx context.Context, from, to, date string) ([]ride, error) {
	req, err := buildRequest(p.cfg, from, to, date)
	if err != nil {
		return nil, err
	}
	body, err := fetch(ctx, p.client, req)
	if err != nil {
		return nil, err
	}
	return parseRides(body)
}

// Poll fetches ticket-search for the target's route+date. Observation.Raw is
// the parsed []ride that Match works on; Items is one SeatItem per ride and
// seat class (for seat_snapshots).
func (p *Provider) Poll(ctx context.Context, targetKey string) (watch.Observation, error) {
	from, to, date, err := parseTargetKey(targetKey)
	if err != nil {
		return watch.Observation{}, err
	}
	rides, err := p.fetchRides(ctx, from, to, date)
	if err != nil {
		return watch.Observation{}, err
	}
	obs := watch.Observation{At: time.Now(), Raw: rides}
	for i := range rides {
		r := &rides[i]
		for _, sc := range r.SeatClasses {
			cls := sc.SeatClass.Name
			if cls == "" {
				cls = sc.SeatClass.Code
			}
			price := sc.PriceOfSeats.Amount
			obs.Items = append(obs.Items, watch.SeatItem{
				TrainNo: fmt.Sprint(r.RideNumber), DepTime: r.hhmm(), Class: cls,
				Free: sc.AvailableNumberOfSeats, Price: &price,
			})
		}
	}
	return obs, nil
}

// Match finds the watched train in the observation. Summary is the line shown
// in lists (and stored as watches.last_result); a train that isn't in the
// results sets Warning (sent once).
func (p *Provider) Match(wp watch.Params, o watch.Observation) watch.MatchResult {
	pr := wp.(*Params)
	rides, _ := o.Raw.([]ride)
	r, ok := findRide(rides, pr)
	if !ok {
		diag := diagnose(rides, pr)
		return watch.MatchResult{Summary: diag, Warning: diag, Details: MatchDetails{Diag: diag}}
	}
	total, lines := seatInfo(r)
	breakdown := strings.Join(lines, ", ")
	if breakdown == "" {
		breakdown = "no classes on sale"
	}
	dep, arr := r.seg()
	d := MatchDetails{
		Found: true, TrainNo: r.RideNumber, DepTime: r.hhmm(),
		DepStation: dep.Station.Name, ArrStation: arr.Station.Name,
		Total: total, Breakdown: breakdown, BookURL: p.BookURL(pr.From, pr.To, pr.Date),
	}
	m := watch.MatchResult{Available: total > 0, Details: d, Summary: "no seats (sold out)"}
	if m.Available {
		m.Summary = fmt.Sprintf("AVAILABLE — %d seats (%s)", total, breakdown)
	}
	return m
}

// ─────────────────────────── watch.Renderer ────────────────────────────────

func (p *Provider) AlertText(watchID int64, wp watch.Params, m watch.MatchResult) string {
	pr := wp.(*Params)
	d, _ := m.Details.(MatchDetails)
	return fmt.Sprintf("✅ Search #%d — seats available!\nN%d %s→%s at %s on %s\n\n%s\nTotal: %d\n\nBook now: %s",
		watchID, d.TrainNo, d.DepStation, d.ArrStation, d.DepTime, pr.Date, d.Breakdown, d.Total, d.BookURL)
}

func (p *Provider) WarningText(watchID int64, _ watch.Params, m watch.MatchResult) string {
	return fmt.Sprintf("⚠️ Search #%d: %s", watchID, m.Warning)
}

func (p *Provider) ExpiredText(watchID int64, wp watch.Params) string {
	pr := wp.(*Params)
	return fmt.Sprintf("🗓 Search #%d (%s %s %s) expired — its date has passed.",
		watchID, RouteLabel(pr.From, pr.To), pr.Date, pr.Target())
}

func (p *Provider) Label(watchID int64, wp watch.Params) string {
	return wp.(*Params).Label(watchID)
}

// DirToken is the short direction token for a departure station: "tb" or "bt".
func DirToken(from string) string {
	if from == TbilisiCode {
		return "tb"
	}
	return "bt"
}
