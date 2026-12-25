// Package config is the single place the process reads its environment. It
// turns env vars into one typed Config with nested per-component sections,
// applies defaults, and validates everything up front so a bad deployment fails
// at startup with every problem listed at once, instead of one at a time (or
// silently falling back to defaults deep inside a parser).
//
// Packages never call os.Getenv themselves: they receive their section as a
// constructor argument. That keeps config testable (Load takes a lookup func)
// and makes the full set of knobs visible in one file.
//
// Two "unset" semantics exist and are kept on purpose, because existing setups
// rely on them:
//   - most vars treat an empty value as unset (run.sh exports WEBAPP_URL="" to
//     override .env, since godotenv never overrides the real environment);
//   - GR's string vars honour a set-but-empty value (e.g. API_CURL_FILE= turns
//     the captured-cURL lookup off), as the old gr.loadConfig did.
package config

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

// Default endpoints of the GR provider.
const (
	DefaultGREndpoint         = "https://gr.com.ge/api/ticket-search"
	DefaultGRScheduleEndpoint = "https://gr.com.ge/api/schedules/core"
)

// minGRInterval is the floor for CHECK_INTERVAL — be polite to the site.
const minGRInterval = time.Minute

// Config is the whole process configuration.
type Config struct {
	Telegram Telegram
	Parsers  Parsers
	WebApp   WebApp
	GR       GR
	Nike     Nike
	Log      Log
}

// Telegram holds the shared bot settings.
type Telegram struct {
	Token           string // TELEGRAM_BOT_TOKEN, required
	BootstrapChatID string // TELEGRAM_CHAT_ID, optional legacy subscriber
	SubscribersFile string // SUBSCRIBERS_FILE
}

// Parsers controls which parsers run.
type Parsers struct {
	Disabled map[string]bool // DISABLED_PARSERS, lowercased names
}

// WebApp configures the Telegram Mini App server.
type WebApp struct {
	URL           string // WEBAPP_URL, fixed public URL (wins over TunnelMetrics)
	TunnelMetrics string // WEBAPP_TUNNEL_METRICS, cloudflared metrics base URL
	Addr          string // WEBAPP_ADDR, local listen address
}

// GR configures the Georgian Railway parser.
type GR struct {
	Passengers string
	Child      string
	Disabled   string

	Interval      time.Duration
	AlertRepeat   time.Duration
	HeartbeatEver time.Duration

	APIEndpoint      string
	ScheduleEndpoint string
	RouteType        int

	SearchesFile string

	CurlFile   string
	APIURL     string
	APIMethod  string
	APIBody    string
	APIHeaders map[string]string
}

// Nike configures the Nike stock parser. GroupKey, StyleColor and TargetSizes
// are required for the parser to run, but missing ones are not a config error:
// nike.New reports them and the bot skips that parser, as before.
type Nike struct {
	GroupKey       string
	StyleColor     string          // upper-cased
	TargetSizesRaw string          // TARGET_SIZES as given ("" = missing)
	TargetSizes    map[string]bool // nil means all sizes ("*")
	Marketplace    string
	Language       string
	Interval       time.Duration
	NotifyOnStart  bool
}

// Log configures log/slog output.
type Log struct {
	Format string     // "text" (default) or "json"
	Level  slog.Level // LOG_LEVEL: debug|info|warn|error
}

// LookupFunc has the signature of os.LookupEnv.
type LookupFunc func(key string) (string, bool)

// FromEnv loads the config from the process environment.
func FromEnv() (*Config, error) { return Load(os.LookupEnv) }

// Load builds the config from lookup, applying defaults and collecting every
// validation error into one joined error.
func Load(lookup LookupFunc) (*Config, error) {
	l := &loader{lookup: lookup}
	c := &Config{}

	c.Telegram = Telegram{
		Token:           l.str("TELEGRAM_BOT_TOKEN", ""),
		BootstrapChatID: l.str("TELEGRAM_CHAT_ID", ""),
		SubscribersFile: l.str("SUBSCRIBERS_FILE", "subscribers.json"),
	}
	if c.Telegram.Token == "" {
		l.fail("TELEGRAM_BOT_TOKEN is required")
	}

	c.Parsers.Disabled = map[string]bool{}
	for _, n := range strings.Split(l.str("DISABLED_PARSERS", ""), ",") {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
			c.Parsers.Disabled[n] = true
		}
	}

	c.WebApp = WebApp{
		URL:           l.str("WEBAPP_URL", ""),
		TunnelMetrics: l.str("WEBAPP_TUNNEL_METRICS", ""),
		Addr:          l.str("WEBAPP_ADDR", ":8090"),
	}

	c.Log = l.logSection()

	// A disabled parser's section is still filled in, but its values are not
	// validated: garbage in an env var for a parser that is off must not stop
	// the process.
	c.GR = l.grSection(!c.Parsers.Disabled["gr"])
	c.Nike = l.nikeSection(!c.Parsers.Disabled["nike"])

	if len(l.errs) > 0 {
		return nil, fmt.Errorf("invalid config:\n  - %s", strings.Join(l.errs, "\n  - "))
	}
	return c, nil
}

func (l *loader) logSection() Log {
	lg := Log{Format: strings.ToLower(l.str("LOG_FORMAT", "text"))}
	if lg.Format != "text" && lg.Format != "json" {
		l.fail(fmt.Sprintf("LOG_FORMAT must be text or json, got %q", lg.Format))
	}
	if v := l.str("LOG_LEVEL", "info"); lg.Level.UnmarshalText([]byte(v)) != nil {
		l.fail(fmt.Sprintf("LOG_LEVEL must be debug, info, warn or error, got %q", v))
	}
	return lg
}

func (l *loader) grSection(validate bool) GR {
	v := l.scoped(validate)
	g := GR{
		Passengers:       v.strSet("PASSENGERS", "1"),
		Child:            v.strSet("CHILD_PASSENGERS", "0"),
		Disabled:         v.strSet("DISABLED_PASSENGERS", "0"),
		APIEndpoint:      v.strSet("API_ENDPOINT", DefaultGREndpoint),
		ScheduleEndpoint: v.strSet("SCHEDULE_ENDPOINT", DefaultGRScheduleEndpoint),
		SearchesFile:     v.strSet("GR_SEARCHES_FILE", "gr_searches.json"),
		CurlFile:         v.strSet("API_CURL_FILE", "request.curl"),
		APIURL:           v.strSet("API_URL", ""),
		APIMethod:        v.strSet("API_METHOD", ""),
		APIBody:          v.strSet("API_BODY", ""),
		APIHeaders:       map[string]string{},
		RouteType:        v.integer("ROUTE_TYPE", 0),
		Interval:         v.dur("CHECK_INTERVAL", 5*time.Minute),
		AlertRepeat:      v.dur("ALERT_REPEAT", 30*time.Minute),
		HeartbeatEver:    v.dur("HEARTBEAT_EVERY", 0), // 0 = off
	}
	if h := v.strSet("API_HEADERS_JSON", ""); h != "" {
		if err := json.Unmarshal([]byte(h), &g.APIHeaders); err != nil {
			v.fail(fmt.Sprintf("API_HEADERS_JSON: invalid JSON object: %v", err))
		}
	}
	if g.Interval < minGRInterval {
		g.Interval = minGRInterval
	}
	return g
}

func (l *loader) nikeSection(validate bool) Nike {
	v := l.scoped(validate)
	n := Nike{
		GroupKey:       v.str("GROUP_KEY", ""),
		StyleColor:     strings.ToUpper(v.str("STYLE_COLOR", "")),
		TargetSizesRaw: v.str("TARGET_SIZES", ""),
		Marketplace:    v.str("MARKETPLACE", "US"),
		Language:       v.str("LANGUAGE", "en"),
		NotifyOnStart:  v.str("NOTIFY_ON_START", "true") == "true",
		Interval:       v.dur("POLL_INTERVAL", 10*time.Minute),
	}
	if n.TargetSizesRaw != "" && n.TargetSizesRaw != "*" {
		n.TargetSizes = map[string]bool{}
		for _, s := range strings.Split(n.TargetSizesRaw, ",") {
			if s = strings.TrimSpace(s); s != "" {
				n.TargetSizes[s] = true
			}
		}
	}
	return n
}

// ─────────────────────────────── helpers ───────────────────────────────────

type loader struct {
	lookup LookupFunc
	errs   []string
	quiet  bool    // collect no errors (section of a disabled parser)
	parent *loader // where errors go for scoped loaders
}

// scoped returns a loader whose errors are dropped unless validate is true.
func (l *loader) scoped(validate bool) *loader {
	return &loader{lookup: l.lookup, quiet: !validate, parent: l}
}

func (l *loader) fail(msg string) {
	switch {
	case l.quiet:
	case l.parent != nil:
		l.parent.fail(msg)
	default:
		l.errs = append(l.errs, msg)
	}
}

// str returns the value of key, or def when it is unset or empty.
func (l *loader) str(key, def string) string {
	if v, _ := l.lookup(key); v != "" {
		return v
	}
	return def
}

// strSet returns the value of key, or def only when it is unset (an empty
// value is honoured).
func (l *loader) strSet(key, def string) string {
	if v, ok := l.lookup(key); ok {
		return v
	}
	return def
}

// dur parses a Go duration ("90s", "5m") or a bare integer meaning minutes.
func (l *loader) dur(key string, def time.Duration) time.Duration {
	v := strings.TrimSpace(l.str(key, ""))
	if v == "" {
		return def
	}
	if d, err := time.ParseDuration(v); err == nil {
		return d
	}
	if n, err := strconv.Atoi(v); err == nil {
		return time.Duration(n) * time.Minute
	}
	l.fail(fmt.Sprintf("%s: invalid duration %q (want e.g. 5m, 90s, or minutes as a number)", key, v))
	return def
}

func (l *loader) integer(key string, def int) int {
	v := strings.TrimSpace(l.str(key, ""))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		l.fail(fmt.Sprintf("%s: invalid integer %q", key, v))
		return def
	}
	return n
}
