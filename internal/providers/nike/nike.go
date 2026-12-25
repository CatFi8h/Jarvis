// Package nike is the Nike stock watch provider: it polls Nike's discover
// availability API for a product group and matches a watch's requested sizes
// of one style (colorway).
//
// Endpoint (one call gives sizes + availability for all colorways in the group):
//
//	GET https://api.nike.com/discover/product_details_availability/v1/
//	    marketplace/{mp}/language/{lang}/consumerChannelId/{ch}/groupKey/{key}
//
// The target key carries everything the request needs —
// "<group_key>/<style_color>/<marketplace>/<language>" — because Poll only gets
// the key. (The task sketch says group+style; marketplace and language change
// the response, so they are part of the target too.)
package nike

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"jarvis-bot/internal/i18n"
	"jarvis-bot/internal/watch"
)

// Name is the provider name (watches.provider).
const Name = "nike"

const (
	apiBase      = "https://api.nike.com/discover/product_details_availability/v1"
	webChannelID = "d9a5bc42-4b9c-4976-858a-f159cf99c647" // nike.com web channel
	userAgent    = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
	nikeCallerID = "com.nike.commerce.nikedotcom.web" // required header value
)

// Params are a nike watch's watches.params.
type Params struct {
	GroupKey    string   `json:"group_key"`   // e.g. GbnAW5Hb
	StyleColor  string   `json:"style_color"` // e.g. IF2857-600
	Sizes       []string `json:"sizes"`       // labels, e.g. ["10","10.5"]; empty = all
	Marketplace string   `json:"marketplace"` // default US
	Language    string   `json:"language"`    // default en
}

func (p *Params) watched(size string) bool {
	if len(p.Sizes) == 0 {
		return true
	}
	for _, s := range p.Sizes {
		if s == size {
			return true
		}
	}
	return false
}

// SizesLabel is "10, 10.5" or "all".
func (p *Params) SizesLabel() string {
	if len(p.Sizes) == 0 {
		return "all"
	}
	return strings.Join(p.Sizes, ", ")
}

// Provider implements watch.Provider for Nike.
type Provider struct {
	client *http.Client
	base   string
}

// New returns the nike provider.
func New() *Provider {
	return &Provider{client: &http.Client{Timeout: 30 * time.Second}, base: apiBase}
}

var (
	_ watch.Provider = (*Provider)(nil)
	_ watch.Renderer = (*Provider)(nil)
)

func (p *Provider) Name() string { return Name }

func (p *Provider) ValidateParams(raw json.RawMessage) (watch.Params, error) {
	var pr Params
	if err := json.Unmarshal(raw, &pr); err != nil {
		return nil, fmt.Errorf("nike params: %w", err)
	}
	if pr.GroupKey == "" || pr.StyleColor == "" {
		return nil, fmt.Errorf("nike params: group_key and style_color are required")
	}
	pr.StyleColor = strings.ToUpper(pr.StyleColor)
	if pr.Marketplace == "" {
		pr.Marketplace = "US"
	}
	if pr.Language == "" {
		pr.Language = "en"
	}
	for _, part := range []string{pr.GroupKey, pr.StyleColor, pr.Marketplace, pr.Language} {
		if strings.Contains(part, "/") {
			return nil, fmt.Errorf("nike params: %q must not contain '/'", part)
		}
	}
	return &pr, nil
}

func (p *Provider) TargetKey(wp watch.Params) string {
	pr := wp.(*Params)
	return strings.Join([]string{pr.GroupKey, pr.StyleColor, pr.Marketplace, pr.Language}, "/")
}

// SizeStatus is one size of the style.
type SizeStatus struct {
	Size      string // label, e.g. "10"
	Localized string // e.g. "M 10 / W 11.5"
	Available bool
	Ship      string // HIGH / MEDIUM / LOW / OOS
}

// HTTPError is a non-200 answer from Nike.
type HTTPError struct {
	Status  int
	Snippet string
}

func (e *HTTPError) Error() string   { return fmt.Sprintf("nike api: HTTP %d: %s", e.Status, e.Snippet) }
func (e *HTTPError) HTTPStatus() int { return e.Status }

func (p *Provider) Poll(ctx context.Context, targetKey string) (watch.Observation, error) {
	parts := strings.Split(targetKey, "/")
	if len(parts) != 4 {
		return watch.Observation{}, fmt.Errorf("bad nike target key %q", targetKey)
	}
	group, style, mp, lang := parts[0], parts[1], parts[2], parts[3]
	u := fmt.Sprintf("%s/marketplace/%s/language/%s/consumerChannelId/%s/groupKey/%s",
		p.base, url.PathEscape(mp), url.PathEscape(lang), webChannelID, url.PathEscape(group))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return watch.Observation{}, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Referer", "https://www.nike.com/")
	req.Header.Set("nike-api-caller-id", nikeCallerID)

	resp, err := p.client.Do(req)
	if err != nil {
		return watch.Observation{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return watch.Observation{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return watch.Observation{}, &HTTPError{Status: resp.StatusCode, Snippet: truncate(string(body), 200)}
	}
	sizes, err := parseSizes(body, style)
	if err != nil {
		return watch.Observation{}, err
	}
	obs := watch.Observation{At: time.Now(), Raw: sizes}
	for _, s := range sizes {
		free := 0
		if s.Available {
			free = 1
		}
		obs.Items = append(obs.Items, watch.SeatItem{TrainNo: style, Class: s.Size, Free: free})
	}
	return obs, nil
}

// Match is available when any requested size is in stock.
func (p *Provider) Match(wp watch.Params, o watch.Observation) watch.MatchResult {
	pr := wp.(*Params)
	sizes, _ := o.Raw.([]SizeStatus)
	var inStock []string
	for _, s := range sizes {
		if pr.watched(s.Size) && s.Available {
			inStock = append(inStock, fmt.Sprintf("%s (ship: %s)", s.Localized, orDash(s.Ship)))
		}
	}
	m := watch.MatchResult{Available: len(inStock) > 0, Details: sizes,
		Link: "https://www.nike.com/t/-/" + pr.StyleColor, Msg: i18n.M("nike.result.out_of_stock")}
	if m.Available {
		m.Msg = i18n.M("nike.result.in_stock", "sizes", strings.Join(inStock, ", "))
	}
	return m
}

// Summarize renders the watched sizes of an observation, one per line (sizes
// and ship codes are Nike's; "" when none of the watched sizes exist).
func Summarize(pr *Params, sizes []SizeStatus) string {
	var b strings.Builder
	for _, s := range sizes {
		if !pr.watched(s.Size) {
			continue
		}
		mark := "❌"
		if s.Available {
			mark = "✅"
		}
		fmt.Fprintf(&b, "%s %s (%s)\n", mark, s.Localized, orDash(s.Ship))
	}
	return strings.TrimRight(b.String(), "\n")
}

// ─────────────────────────── watch.Renderer ────────────────────────────────

func (p *Provider) AlertMsg(watchID int64, wp watch.Params, m watch.MatchResult) i18n.Msg {
	pr := wp.(*Params)
	sizes, _ := m.Details.([]SizeStatus)
	var lines []string
	for _, s := range sizes {
		if pr.watched(s.Size) && s.Available {
			lines = append(lines, fmt.Sprintf("%s (ship: %s)", s.Localized, orDash(s.Ship)))
		}
	}
	return i18n.M("nike.alert", "style", pr.StyleColor, "sizes", strings.Join(lines, "\n"))
}

func (p *Provider) WarningMsg(watchID int64, _ watch.Params, m watch.MatchResult) i18n.Msg {
	return i18n.M("nike.warning", "id", watchID, "detail", m.Warning)
}

func (p *Provider) ExpiredMsg(watchID int64, _ watch.Params) i18n.Msg {
	return i18n.M("nike.expired", "id", watchID)
}

func (p *Provider) Label(watchID int64, wp watch.Params) string {
	pr := wp.(*Params)
	return fmt.Sprintf("#%d 👟 %s (sizes: %s)", watchID, pr.StyleColor, pr.SizesLabel())
}

// ---------- Nike API types ----------

type availResponse struct {
	GroupKey string      `json:"groupKey"`
	Sizes    []sizeEntry `json:"sizes"`
}

type sizeEntry struct {
	Label          string `json:"label"`
	LocalizedLabel string `json:"localizedLabel"`
	ProductCode    string `json:"productCode"`
	MerchSkuID     string `json:"merchSkuId"`
	Availability   struct {
		IsAvailable bool   `json:"isAvailable"`
		Ship        string `json:"ship"`
	} `json:"availability"`
}

func parseSizes(body []byte, styleColor string) ([]SizeStatus, error) {
	var ar availResponse
	if err := json.Unmarshal(body, &ar); err != nil {
		return nil, fmt.Errorf("decode: %w (body: %s)", err, truncate(string(body), 300))
	}
	var out []SizeStatus
	for _, s := range ar.Sizes {
		if !strings.EqualFold(s.ProductCode, styleColor) {
			continue
		}
		out = append(out, SizeStatus{
			Size:      s.Label,
			Localized: s.LocalizedLabel,
			Available: s.Availability.IsAvailable,
			Ship:      s.Availability.Ship,
		})
	}
	if len(out) == 0 {
		codes := map[string]bool{}
		for _, s := range ar.Sizes {
			codes[s.ProductCode] = true
		}
		return nil, fmt.Errorf("style %s not found in group; styles present: %s",
			styleColor, strings.Join(sortedKeys(codes), ", "))
	}
	sort.Slice(out, func(i, j int) bool { return sizeLess(out[i].Size, out[j].Size) })
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// sizeLess sorts numeric labels numerically ("9.5" < "10"), falling back to
// string comparison for non-numeric labels.
func sizeLess(a, b string) bool {
	var fa, fb float64
	_, errA := fmt.Sscanf(a, "%f", &fa)
	_, errB := fmt.Sscanf(b, "%f", &fb)
	if errA == nil && errB == nil {
		return fa < fb
	}
	return a < b
}
