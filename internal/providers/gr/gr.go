// Package gr is the gr.com.ge (Georgian Railway) watch provider: it builds the
// ticket-search request for a route+date, parses rides and seat classes, and
// matches a watch's train (number and/or departure time) against them. It also
// lists a day's trains for the UI (Trains: the schedules/core timetable merged
// with ticket-search seats).
//
// Request building honours the optional overrides from config: a captured
// "Copy as cURL" request (API_CURL_FILE, default request.curl) supplies auth
// cookies/headers, else API_URL/API_BODY, else the known default POST. Polling
// itself (when, how often, how politely) is internal/watch's job.
package gr

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"jarvis-bot/internal/i18n"
	"jarvis-bot/internal/platform/config"
)

// Name is the provider name (watches.provider).
const Name = "gr"

// ─────────────────────────────── stations ──────────────────────────────────

const (
	TbilisiCode = "56014"
	BatumiCode  = "57151"
)

func StationName(code string) string {
	switch code {
	case TbilisiCode:
		return "Tbilisi"
	case BatumiCode:
		return "Batumi"
	}
	return code
}

// ParseDirection maps a user token to (from, to) station codes.
// "tb"/"tbilisi"/"tbilisi-batumi" → Tbilisi→Batumi; "bt"/"batumi"/... → back.
func ParseDirection(tok string) (from, to string, ok bool) {
	t := strings.ToLower(strings.TrimSpace(tok))
	switch {
	case t == "":
		return "", "", false
	case strings.HasPrefix(t, "t"):
		return TbilisiCode, BatumiCode, true
	case strings.HasPrefix(t, "b"):
		return BatumiCode, TbilisiCode, true
	}
	return "", "", false
}

func RouteLabel(from, to string) string {
	return StationName(from) + "→" + StationName(to)
}

// ─────────────────────────────── config ────────────────────────────────────

// Config is the GR section of the process config (internal/platform/config);
// the alias keeps the package's existing name for it.
type Config = config.GR

// LangTemplate in a book link stands for the reader's language; links built
// once per poll (shared by every watcher) use it, and watch.LocalizeLink fills
// it in per recipient.
const LangTemplate = "{lang}"

// siteLang maps our language to gr.com.ge's path segment (the site has ka, en,
// ru and am); anything else gets English. LangTemplate passes through.
func siteLang(lang string) string {
	switch lang {
	case "en", "ru", "ka", LangTemplate:
		return lang
	}
	return "en"
}

// bookURL is the gr.com.ge search page for a route and date in lang, with the
// configured passenger counts — the page lists that day's trains and seats.
func bookURL(c *Config, lang, from, to, date string) string {
	return fmt.Sprintf("https://gr.com.ge/%s/search?startStationCode=%s&endStationCode=%s"+
		"&departureDateFrom=%s&standard_passengers=%s&child_passengers=%s&disabled_passengers=%s",
		siteLang(lang), from, to, date, c.Passengers, c.Child, c.Disabled)
}

// SalesWindowDays: gr.com.ge sells online tickets this many calendar days
// ahead, counting today ("Electronic travel documents for trains are sold up
// to 20 calendar days before the train's departure" — terms; on 2026-12-27
// the ticket search had seats for today+19 and nothing from today+20).
const SalesWindowDays = 20

// LastSaleDate is the last date on sale today (Tbilisi): today + 19.
func LastSaleDate(now time.Time) string {
	return now.In(tbilisiLoc).AddDate(0, 0, SalesWindowDays-1).Format("2006-01-02")
}

// Today is today's date in Tbilisi.
func Today(now time.Time) string { return now.In(tbilisiLoc).Format("2006-01-02") }

var tbilisiLoc = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Tbilisi"); err == nil {
		return loc
	}
	return time.FixedZone("GET", 4*60*60)
}()

// ─────────────────────────── request building ──────────────────────────────

type request struct {
	method  string
	url     string
	headers map[string]string
	body    string
}

var dateRe = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)

type searchBody struct {
	StartStationCode   string `json:"startStationCode"`
	EndStationCode     string `json:"endStationCode"`
	DepartureDateFrom  string `json:"departureDateFrom"`
	StandardPassengers int    `json:"standard_passengers"`
	ChildPassengers    int    `json:"child_passengers"`
	DisabledPassengers int    `json:"disabled_passengers"`
	RouteType          int    `json:"routeType"`
}

// buildRequest constructs a poll request for one route+date. Priority:
// (1) captured cURL in CurlFile, (2) explicit API_URL + API_BODY, (3) the known
// default POST. Captured/explicit requests get their station codes and date
// rewritten to the requested route.
func buildRequest(c *Config, from, to, date string) (*request, error) {
	if raw, err := os.ReadFile(c.CurlFile); err == nil {
		if curl := stripComments(string(raw)); strings.Contains(curl, "http") {
			r := parseCurl(curl)
			return applyOverrides(c, r, from, to, date), nil
		}
	}

	if c.APIURL != "" {
		method := c.APIMethod
		if method == "" {
			if c.APIBody != "" {
				method = http.MethodPost
			} else {
				method = http.MethodGet
			}
		}
		r := &request{method: method, url: c.APIURL, headers: defaultHeaders(), body: c.APIBody}
		for k, v := range c.APIHeaders {
			r.headers[k] = v
		}
		return applyOverrides(c, r, from, to, date), nil
	}

	body, err := json.Marshal(searchBody{
		StartStationCode:   from,
		EndStationCode:     to,
		DepartureDateFrom:  date,
		StandardPassengers: atoiDefault(c.Passengers, 1),
		ChildPassengers:    atoiDefault(c.Child, 0),
		DisabledPassengers: atoiDefault(c.Disabled, 0),
		RouteType:          c.RouteType,
	})
	if err != nil {
		return nil, err
	}
	return &request{
		method:  http.MethodPost,
		url:     c.APIEndpoint,
		headers: defaultHeaders(),
		body:    string(body),
	}, nil
}

func defaultHeaders() map[string]string {
	return map[string]string{
		"Content-Type": "application/json",
		"Accept":       "application/json",
		"User-Agent":   "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36",
		"Origin":       "https://gr.com.ge",
		"Referer":      "https://gr.com.ge/en/search",
	}
}

// applyOverrides forces the target route/date onto a captured request: dates via
// regex, station codes via query params and JSON body fields.
func applyOverrides(c *Config, r *request, from, to, date string) *request {
	r.url = dateRe.ReplaceAllString(r.url, date)
	r.body = dateRe.ReplaceAllString(r.body, date)
	r.body = setJSONField(r.body, "startStationCode", from)
	r.body = setJSONField(r.body, "endStationCode", to)
	if u, err := url.Parse(r.url); err == nil {
		q := u.Query()
		override(q, "startStationCode", from)
		override(q, "endStationCode", to)
		override(q, "departureDateFrom", date)
		override(q, "standard_passengers", c.Passengers)
		override(q, "child_passengers", c.Child)
		override(q, "disabled_passengers", c.Disabled)
		if len(q) > 0 {
			u.RawQuery = q.Encode()
			r.url = u.String()
		}
	}
	return r
}

// setJSONField rewrites "key":"..." or "key":123 in a raw JSON body.
func setJSONField(body, key, val string) string {
	if body == "" {
		return body
	}
	re := regexp.MustCompile(`"` + regexp.QuoteMeta(key) + `"\s*:\s*("[^"]*"|\d+)`)
	return re.ReplaceAllString(body, `"`+key+`":"`+val+`"`)
}

func stripComments(s string) string {
	var b strings.Builder
	for _, ln := range strings.Split(s, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		b.WriteString(ln)
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}

func atoiDefault(s string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
		return n
	}
	return def
}

func override(q url.Values, key, val string) {
	if _, ok := q[key]; ok && val != "" {
		q.Set(key, val)
	}
}

// parseCurl turns a browser "Copy as cURL" string into a request.
func parseCurl(curl string) *request {
	curl = strings.TrimSpace(curl)
	if curl == "" {
		return nil
	}
	curl = strings.ReplaceAll(curl, "\\\n", " ")
	toks := shellSplit(curl)
	if len(toks) > 0 && toks[0] == "curl" {
		toks = toks[1:]
	}
	r := &request{headers: map[string]string{}}
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		next := func() string {
			if i+1 < len(toks) {
				i++
				return toks[i]
			}
			return ""
		}
		switch {
		case t == "-X" || t == "--request":
			r.method = next()
		case t == "-H" || t == "--header":
			if k, v, ok := strings.Cut(next(), ":"); ok {
				r.headers[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		case t == "-d" || t == "--data" || t == "--data-raw" || t == "--data-binary" || t == "--data-urlencode":
			r.body = next()
		case t == "-b" || t == "--cookie":
			r.headers["Cookie"] = next()
		case strings.HasPrefix(t, "http"):
			r.url = t
		default:
			// "curl" itself and no-arg flags we ignore (--compressed, -s, -L, -k, ...)
		}
	}
	if r.method == "" {
		if r.body != "" {
			r.method = http.MethodPost
		} else {
			r.method = http.MethodGet
		}
	}
	return r
}

// shellSplit is a minimal tokenizer handling ' and " quoting.
func shellSplit(s string) []string {
	var out []string
	var cur strings.Builder
	inTok := false
	for i := 0; i < len(s); {
		c := s[i]
		switch c {
		case '\'':
			inTok = true
			i++
			for i < len(s) && s[i] != '\'' {
				cur.WriteByte(s[i])
				i++
			}
			i++
		case '"':
			inTok = true
			i++
			for i < len(s) && s[i] != '"' {
				if s[i] == '\\' && i+1 < len(s) {
					i++
				}
				cur.WriteByte(s[i])
				i++
			}
			i++
		case ' ', '\t', '\n', '\r':
			if inTok {
				out = append(out, cur.String())
				cur.Reset()
				inTok = false
			}
			i++
		default:
			inTok = true
			cur.WriteByte(c)
			i++
		}
	}
	if inTok {
		out = append(out, cur.String())
	}
	return out
}

// ───────────────────── response schema (gr.com.ge) ─────────────────────────

type ride struct {
	RideNumber int    `json:"rideNumber"`
	StartDate  string `json:"startDate"`
	// rideStartStation/rideEndStation are the train's full route endpoints (an
	// international train Yerevan→Batumi shows Yerevan there, with Yerevan
	// departure times). startStation/endStation are the SEARCHED segment
	// (e.g. Tbilisi→Batumi) — always prefer those for matching and display.
	RideStartStation rideStation `json:"rideStartStation"`
	RideEndStation   rideStation `json:"rideEndStation"`
	StartStation     rideStation `json:"startStation"`
	EndStation       rideStation `json:"endStation"`
	SeatClasses      []seatAvail `json:"availableSeatsClasses"`
}

type rideStation struct {
	Station struct {
		Code string `json:"code"`
		Name string `json:"name"`
	} `json:"station"`
	DepartureTime       string `json:"departureTime"` // "08:00:00" (local)
	DepartureTimeHour   int    `json:"departureTimeHour"`
	DepartureTimeMinute int    `json:"departureTimeMinute"`
	ArrivalTime         string `json:"arrivalTime"` // "07:07:00" (local)
}

// seg returns the searched-segment stations, falling back to the ride's own
// endpoints when the segment fields are absent (older response shape).
func (r *ride) seg() (dep, arr *rideStation) {
	dep, arr = &r.StartStation, &r.EndStation
	if dep.Station.Code == "" {
		dep = &r.RideStartStation
	}
	if arr.Station.Code == "" {
		arr = &r.RideEndStation
	}
	return dep, arr
}

type seatAvail struct {
	AvailableNumberOfSeats int `json:"availableNumberOfSeats"`
	SeatClass              struct {
		Code string `json:"code"`
		Name string `json:"name"`
	} `json:"seatClass"`
	PriceOfSeats struct {
		Amount       float64 `json:"amount"`
		CurrencyCode string  `json:"currencyCode"`
	} `json:"priceOfSeats"`
}

func (r *ride) hhmm() string {
	dep, _ := r.seg()
	return fmt.Sprintf("%02d:%02d", dep.DepartureTimeHour, dep.DepartureTimeMinute)
}

// arrHHMM is the searched-segment arrival time ("" if unknown).
func (r *ride) arrHHMM() string {
	_, arr := r.seg()
	return NormHHMM(arr.ArrivalTime)
}

// parseRides handles both [[...]] and [...] shapes.
func parseRides(body []byte) ([]ride, error) {
	var nested [][]ride
	if err := json.Unmarshal(body, &nested); err == nil {
		var all []ride
		for _, grp := range nested {
			all = append(all, grp...)
		}
		return all, nil
	}
	var flat []ride
	if err := json.Unmarshal(body, &flat); err == nil {
		return flat, nil
	}
	return nil, fmt.Errorf("unexpected response shape")
}

// NormHHMM turns "8:0", "08:00", "08:00:00" into "08:00" ("" stays "").
func NormHHMM(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	parts := strings.Split(s, ":")
	h, _ := strconv.Atoi(parts[0])
	m := 0
	if len(parts) > 1 {
		m, _ = strconv.Atoi(parts[1])
	}
	return fmt.Sprintf("%02d:%02d", h, m)
}

// findRide returns the ride matching a watch's train number and/or time.
func findRide(rides []ride, s *Params) (*ride, bool) {
	wantNum, hasNum := 0, false
	if s.TrainNo != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(s.TrainNo)); err == nil {
			wantNum, hasNum = n, true
		}
	}
	wantTime := NormHHMM(s.DepTime)
	hasTime := wantTime != ""

	for i := range rides {
		r := &rides[i]
		dep, _ := r.seg()
		numOK := !hasNum || r.RideNumber == wantNum
		timeOK := !hasTime || r.hhmm() == wantTime ||
			strings.HasPrefix(dep.DepartureTime, wantTime)
		if numOK && timeOK {
			return r, true
		}
	}
	return nil, false
}

// seatInfo totals available seats and returns a per-class breakdown.
func seatInfo(r *ride) (total int, lines []string) {
	for _, sc := range r.SeatClasses {
		total += sc.AvailableNumberOfSeats
		nm := sc.SeatClass.Name
		if nm == "" {
			nm = sc.SeatClass.Code
		}
		lines = append(lines, fmt.Sprintf("%s: %d @ %g %s",
			nm, sc.AvailableNumberOfSeats, sc.PriceOfSeats.Amount, sc.PriceOfSeats.CurrencyCode))
	}
	return total, lines
}

func summarizeRides(rides []ride) string {
	parts := make([]string, 0, len(rides))
	for i := range rides {
		r := &rides[i]
		t, _ := seatInfo(r)
		parts = append(parts, fmt.Sprintf("N%d@%s(%d)", r.RideNumber, r.hhmm(), t))
	}
	return strings.Join(parts, ", ")
}

// diagnose explains why findRide returned nothing for a watch.
func diagnose(rides []ride, s *Params) i18n.Msg {
	if s.TrainNo != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(s.TrainNo)); err == nil {
			for i := range rides {
				if rides[i].RideNumber == n {
					got := rides[i].hhmm()
					if s.DepTime != "" && NormHHMM(s.DepTime) != got {
						return i18n.M("gr.diag.wrong_time", "train", n, "got", got, "want", s.DepTime)
					}
					return i18n.M("gr.diag.found", "train", n, "time", got)
				}
			}
			return i18n.M("gr.diag.missing", "train", n, "date", s.Date, "trains", summarizeRides(rides))
		}
	}
	return i18n.M("gr.diag.none", "trains", summarizeRides(rides))
}

// ─────────────────────────────── HTTP fetch ────────────────────────────────

// HTTPError is a non-2xx answer from gr.com.ge; the scheduler records its
// status in poll_runs.
type HTTPError struct {
	Status  int
	Snippet string
}

func (e *HTTPError) Error() string   { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Snippet) }
func (e *HTTPError) HTTPStatus() int { return e.Status }

func fetch(ctx context.Context, client *http.Client, r *request) ([]byte, error) {
	var br io.Reader
	if r.body != "" {
		br = strings.NewReader(r.body)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, r.url, br)
	if err != nil {
		return nil, err
	}
	for k, v := range r.headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		snippet := string(body)
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return nil, &HTTPError{Status: resp.StatusCode, Snippet: snippet}
	}
	return body, nil
}
