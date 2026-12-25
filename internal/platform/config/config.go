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
	"sort"
	"strconv"
	"strings"
)

// Default endpoints of the GR provider.
const (
	DefaultGREndpoint         = "https://gr.com.ge/api/ticket-search"
	DefaultGRScheduleEndpoint = "https://gr.com.ge/api/schedules/core"
)

// obsoleteVars moved to app_settings (T04); still setting them is reported so
// a stale .env doesn't silently do nothing.
var obsoleteVars = map[string]string{
	"CHECK_INTERVAL":  "gr.check_interval",
	"ALERT_REPEAT":    "alert_repeat",
	"HEARTBEAT_EVERY": "heartbeat_every",
	"POLL_INTERVAL":   "nike.check_interval",
	"NOTIFY_ON_START": "",
}

// Config is the whole process configuration.
type Config struct {
	Telegram  Telegram
	Providers Providers
	WebApp    WebApp
	GR        GR
	Nike      Nike
	Log       Log
	DB        DB

	// Ignored lists env vars that are set but no longer used (logged at startup).
	Ignored []string
}

// Telegram holds the shared bot settings.
type Telegram struct {
	Token           string  // TELEGRAM_BOT_TOKEN, required
	BootstrapChatID string  // TELEGRAM_CHAT_ID, optional legacy subscriber
	AdminIDs        []int64 // ADMIN_TELEGRAM_IDS: these users become admins
}

// Providers controls which watch providers (and their commands) run.
type Providers struct {
	Disabled map[string]bool // DISABLED_PROVIDERS (or legacy DISABLED_PARSERS), lowercased names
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

	APIEndpoint      string
	ScheduleEndpoint string
	RouteType        int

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
}

// DB configures the Postgres connection.
type DB struct {
	URL            string // DATABASE_URL, required (postgres://user:pass@host:5432/db?sslmode=disable)
	MaxConns       int32  // DB_MAX_CONNS, pool size
	MigrateOnStart bool   // MIGRATE_ON_START, apply pending migrations when serve starts
}

// Log configures log/slog output.
type Log struct {
	Format string     // "text" (default) or "json"
	Level  slog.Level // LOG_LEVEL: debug|info|warn|error
}

// LookupFunc has the signature of os.LookupEnv.
type LookupFunc func(key string) (string, bool)

// FromEnv loads the full config (for `serve`) from the process environment.
func FromEnv() (*Config, error) { return Load(os.LookupEnv) }

// MigrateFromEnv loads the config for `jarvis migrate`, see LoadMigrate.
func MigrateFromEnv() (*Config, error) { return LoadMigrate(os.LookupEnv) }

// LoadMigrate builds a config in which only the DB and Log sections are
// filled and validated: running migrations must not require a bot token or
// parser settings.
func LoadMigrate(lookup LookupFunc) (*Config, error) {
	l := &loader{lookup: lookup}
	c := &Config{Log: l.logSection(), DB: l.dbSection()}
	return c, l.err()
}

// Load builds the config from lookup, applying defaults and collecting every
// validation error into one joined error.
func Load(lookup LookupFunc) (*Config, error) {
	l := &loader{lookup: lookup}
	c := &Config{}

	c.Telegram = Telegram{
		Token:           l.str("TELEGRAM_BOT_TOKEN", ""),
		BootstrapChatID: l.str("TELEGRAM_CHAT_ID", ""),
	}
	for _, part := range strings.Split(l.str("ADMIN_TELEGRAM_IDS", ""), ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id <= 0 {
			l.fail(fmt.Sprintf("ADMIN_TELEGRAM_IDS: %q is not a Telegram user id", part))
			continue
		}
		c.Telegram.AdminIDs = append(c.Telegram.AdminIDs, id)
	}
	if c.Telegram.Token == "" {
		l.fail("TELEGRAM_BOT_TOKEN is required")
	}

	c.Providers.Disabled = map[string]bool{}
	disabled := l.str("DISABLED_PROVIDERS", l.str("DISABLED_PARSERS", ""))
	for _, n := range strings.Split(disabled, ",") {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
			c.Providers.Disabled[n] = true
		}
	}
	for k, setting := range obsoleteVars {
		if _, set := l.lookup(k); set {
			msg := k + " is no longer read"
			if setting != "" {
				msg += "; the value now lives in app_settings key " + setting
			}
			c.Ignored = append(c.Ignored, msg)
		}
	}
	sort.Strings(c.Ignored)

	c.WebApp = WebApp{
		URL:           l.str("WEBAPP_URL", ""),
		TunnelMetrics: l.str("WEBAPP_TUNNEL_METRICS", ""),
		Addr:          l.str("WEBAPP_ADDR", ":8090"),
	}

	c.Log = l.logSection()
	c.DB = l.dbSection()

	// A disabled parser's section is still filled in, but its values are not
	// validated: garbage in an env var for a parser that is off must not stop
	// the process.
	c.GR = l.grSection(!c.Providers.Disabled["gr"])
	c.Nike = l.nikeSection(!c.Providers.Disabled["nike"])

	if err := l.err(); err != nil {
		return nil, err
	}
	return c, nil
}

func (l *loader) err() error {
	if len(l.errs) == 0 {
		return nil
	}
	return fmt.Errorf("invalid config:\n  - %s", strings.Join(l.errs, "\n  - "))
}

func (l *loader) dbSection() DB {
	d := DB{
		URL:            l.str("DATABASE_URL", ""),
		MigrateOnStart: l.boolean("MIGRATE_ON_START", true),
	}
	if d.URL == "" {
		l.fail("DATABASE_URL is required (e.g. postgres://jarvis:secret@localhost:5432/jarvis?sslmode=disable)")
	}
	if n := l.integer("DB_MAX_CONNS", 10); n < 1 || n > 1000 {
		l.fail(fmt.Sprintf("DB_MAX_CONNS must be between 1 and 1000, got %d", n))
	} else {
		d.MaxConns = int32(n)
	}
	return d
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
		CurlFile:         v.strSet("API_CURL_FILE", "request.curl"),
		APIURL:           v.strSet("API_URL", ""),
		APIMethod:        v.strSet("API_METHOD", ""),
		APIBody:          v.strSet("API_BODY", ""),
		APIHeaders:       map[string]string{},
		RouteType:        v.integer("ROUTE_TYPE", 0),
	}
	if h := v.strSet("API_HEADERS_JSON", ""); h != "" {
		if err := json.Unmarshal([]byte(h), &g.APIHeaders); err != nil {
			v.fail(fmt.Sprintf("API_HEADERS_JSON: invalid JSON object: %v", err))
		}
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

func (l *loader) boolean(key string, def bool) bool {
	v := strings.TrimSpace(l.str(key, ""))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		l.fail(fmt.Sprintf("%s: invalid boolean %q (want true or false)", key, v))
		return def
	}
	return b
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

// TestDatabaseURL returns TEST_DATABASE_URL, the Postgres used by DB tests
// (internal/store/storetest); "" means DB tests are skipped. It lives here so
// env is still read in exactly one package.
func TestDatabaseURL() string {
	v, _ := os.LookupEnv("TEST_DATABASE_URL")
	return v
}

// InCI reports whether we run under CI (GitHub Actions sets CI=true). DB
// tests fail instead of skipping there, so a broken TEST_DATABASE_URL can't
// silently turn them off.
func InCI() bool {
	v, _ := os.LookupEnv("CI")
	return v == "true"
}
