package config

import (
	"log/slog"
	"reflect"
	"strings"
	"testing"
)

// env builds a LookupFunc over a fixed map, so tests never touch the real
// process environment.
func env(m map[string]string) LookupFunc {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func mustLoad(t *testing.T, m map[string]string) *Config {
	t.Helper()
	c, err := Load(env(m))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return c
}

func TestDefaults(t *testing.T) {
	c := mustLoad(t, map[string]string{"TELEGRAM_BOT_TOKEN": "tok", "DATABASE_URL": "postgres://x"})

	want := &Config{
		Telegram:  Telegram{Token: "tok"},
		Providers: Providers{Disabled: map[string]bool{}},
		WebApp:    WebApp{Addr: ":8090"},
		GR: GR{
			Passengers: "1", Child: "0", Disabled: "0",
			APIEndpoint: DefaultGREndpoint, ScheduleEndpoint: DefaultGRScheduleEndpoint,
			CurlFile:   "request.curl",
			APIHeaders: map[string]string{},
		},
		Nike: Nike{Marketplace: "US", Language: "en"},
		Log:  Log{Format: "text", Level: slog.LevelInfo},
		DB:   DB{URL: "postgres://x", MaxConns: 10, MigrateOnStart: true},
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("defaults:\n got %+v\nwant %+v", c, want)
	}
}

func TestOverrides(t *testing.T) {
	c := mustLoad(t, map[string]string{
		"TELEGRAM_BOT_TOKEN":    "tok",
		"DATABASE_URL":          "postgres://u:p@h/db",
		"DB_MAX_CONNS":          "4",
		"MIGRATE_ON_START":      "false",
		"TELEGRAM_CHAT_ID":      "42",
		"DISABLED_PROVIDERS":    " Nike , ,gr",
		"WEBAPP_URL":            "https://x.example",
		"WEBAPP_TUNNEL_METRICS": "http://127.0.0.1:20241",
		"WEBAPP_ADDR":           ":9000",
		"PASSENGERS":            "2",
		"ROUTE_TYPE":            "1",
		"API_HEADERS_JSON":      `{"Cookie":"a=b"}`,
		"GROUP_KEY":             "G",
		"STYLE_COLOR":           "if2857-600",
		"TARGET_SIZES":          "10, 10.5,",
		"LOG_FORMAT":            "JSON",
		"LOG_LEVEL":             "debug",
	})

	checks := []struct {
		name      string
		got, want any
	}{
		{"chat id", c.Telegram.BootstrapChatID, "42"},
		{"disabled", c.Providers.Disabled, map[string]bool{"nike": true, "gr": true}},
		{"webapp url", c.WebApp.URL, "https://x.example"},
		{"tunnel", c.WebApp.TunnelMetrics, "http://127.0.0.1:20241"},
		{"addr", c.WebApp.Addr, ":9000"},
		{"passengers", c.GR.Passengers, "2"},
		{"route type", c.GR.RouteType, 1},
		{"headers", c.GR.APIHeaders, map[string]string{"Cookie": "a=b"}},
		{"style", c.Nike.StyleColor, "IF2857-600"},
		{"sizes", c.Nike.TargetSizes, map[string]bool{"10": true, "10.5": true}},
		{"log format", c.Log.Format, "json"},
		{"log level", c.Log.Level, slog.LevelDebug},
		{"db url", c.DB.URL, "postgres://u:p@h/db"},
		{"db max conns", c.DB.MaxConns, int32(4)},
		{"migrate on start", c.DB.MigrateOnStart, false},
	}
	for _, tc := range checks {
		if !reflect.DeepEqual(tc.got, tc.want) {
			t.Errorf("%s: got %#v, want %#v", tc.name, tc.got, tc.want)
		}
	}
}

func TestEmptySemantics(t *testing.T) {
	c := mustLoad(t, map[string]string{
		"TELEGRAM_BOT_TOKEN": "tok", "DATABASE_URL": "postgres://x",
		"WEBAPP_URL":    "", // empty = unset (run.sh relies on this)
		"WEBAPP_ADDR":   "", // empty = default
		"API_CURL_FILE": "", // GR honours set-but-empty
		"TARGET_SIZES":  "*",
	})
	if c.WebApp.URL != "" || c.WebApp.Addr != ":8090" {
		t.Errorf("webapp: %+v", c.WebApp)
	}
	if c.GR.CurlFile != "" {
		t.Errorf("CurlFile = %q, want empty", c.GR.CurlFile)
	}
	if c.Nike.TargetSizes != nil || c.Nike.TargetSizesRaw != "*" {
		t.Errorf("sizes * should mean all: %+v", c.Nike)
	}
}

func TestDisabledProvidersLegacyName(t *testing.T) {
	c := mustLoad(t, map[string]string{"TELEGRAM_BOT_TOKEN": "tok", "DATABASE_URL": "postgres://x", "DISABLED_PARSERS": "nike"})
	if !c.Providers.Disabled["nike"] {
		t.Fatal("DISABLED_PARSERS should still be accepted")
	}
	c = mustLoad(t, map[string]string{"TELEGRAM_BOT_TOKEN": "tok", "DATABASE_URL": "postgres://x",
		"DISABLED_PARSERS": "nike", "DISABLED_PROVIDERS": "gr"})
	if c.Providers.Disabled["nike"] || !c.Providers.Disabled["gr"] {
		t.Fatalf("DISABLED_PROVIDERS should win: %v", c.Providers.Disabled)
	}
}

func TestObsoleteVarsReported(t *testing.T) {
	c := mustLoad(t, map[string]string{"TELEGRAM_BOT_TOKEN": "tok", "DATABASE_URL": "postgres://x",
		"CHECK_INTERVAL": "1m", "HEARTBEAT_EVERY": "0"})
	if len(c.Ignored) != 2 || !strings.Contains(c.Ignored[0], "app_settings key gr.check_interval") ||
		!strings.Contains(c.Ignored[1], "heartbeat_every") {
		t.Fatalf("ignored = %v", c.Ignored)
	}
}

func TestInvalid(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want []string // substrings that must all appear in the one error
	}{
		{
			name: "missing token",
			env:  map[string]string{},
			want: []string{"TELEGRAM_BOT_TOKEN is required", "DATABASE_URL is required"},
		},
		{
			name: "bad db settings",
			env:  map[string]string{"TELEGRAM_BOT_TOKEN": "t", "DATABASE_URL": "postgres://x", "DB_MAX_CONNS": "0", "MIGRATE_ON_START": "maybe"},
			want: []string{"DB_MAX_CONNS must be between 1 and 1000", `MIGRATE_ON_START: invalid boolean "maybe"`},
		},
		{
			name: "all errors at once",
			env: map[string]string{
				"ROUTE_TYPE": "x", "API_HEADERS_JSON": "{",
				"LOG_FORMAT": "xml", "LOG_LEVEL": "loud",
			},
			want: []string{
				"TELEGRAM_BOT_TOKEN is required", "ROUTE_TYPE",
				"API_HEADERS_JSON", "LOG_FORMAT", "LOG_LEVEL",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(env(tc.env))
			if err == nil {
				t.Fatal("expected error")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not mention %q", err, w)
				}
			}
		})
	}
}

func TestDisabledParserNotValidated(t *testing.T) {
	c := mustLoad(t, map[string]string{
		"TELEGRAM_BOT_TOKEN": "tok", "DATABASE_URL": "postgres://x",
		"DISABLED_PARSERS": "gr",
		"ROUTE_TYPE":       "garbage",
	})
	if c.GR.RouteType != 0 {
		t.Fatalf("disabled gr should fall back to default, got %d", c.GR.RouteType)
	}
}

func TestLoadMigrate(t *testing.T) {
	// migrate needs only DATABASE_URL: no bot token, parser config not checked.
	c, err := LoadMigrate(env(map[string]string{"DATABASE_URL": "postgres://x", "CHECK_INTERVAL": "abc"}))
	if err != nil {
		t.Fatalf("LoadMigrate: %v", err)
	}
	if c.DB.URL != "postgres://x" || c.DB.MaxConns != 10 {
		t.Fatalf("db section: %+v", c.DB)
	}
	if _, err := LoadMigrate(env(map[string]string{})); err == nil || !strings.Contains(err.Error(), "DATABASE_URL is required") {
		t.Fatalf("want DATABASE_URL error, got %v", err)
	}
}

func TestAdminIDs(t *testing.T) {
	c := mustLoad(t, map[string]string{"TELEGRAM_BOT_TOKEN": "tok", "DATABASE_URL": "postgres://x", "ADMIN_TELEGRAM_IDS": " 178954149, 42 ,"})
	if len(c.Telegram.AdminIDs) != 2 || c.Telegram.AdminIDs[0] != 178954149 || c.Telegram.AdminIDs[1] != 42 {
		t.Fatalf("admins %v", c.Telegram.AdminIDs)
	}
	if _, err := Load(env(map[string]string{"TELEGRAM_BOT_TOKEN": "tok", "DATABASE_URL": "postgres://x", "ADMIN_TELEGRAM_IDS": "igor"})); err == nil || !strings.Contains(err.Error(), "ADMIN_TELEGRAM_IDS") {
		t.Fatalf("bad admin id: %v", err)
	}
}
