package log

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"jarvis-bot/internal/platform/config"
)

func TestNew(t *testing.T) {
	cases := []struct {
		name  string
		cfg   config.Log
		check func(t *testing.T, out string)
	}{
		{"json", config.Log{Format: "json", Level: slog.LevelInfo}, func(t *testing.T, out string) {
			var m map[string]any
			if err := json.Unmarshal([]byte(out), &m); err != nil {
				t.Fatalf("not JSON: %q", out)
			}
			if m["component"] != "gr" || m["msg"] != "hello" {
				t.Fatalf("unexpected record: %v", m)
			}
		}},
		{"text", config.Log{Format: "text", Level: slog.LevelInfo}, func(t *testing.T, out string) {
			if !strings.Contains(out, "component=gr") || !strings.Contains(out, "msg=hello") {
				t.Fatalf("unexpected text: %q", out)
			}
		}},
		{"level filters", config.Log{Format: "text", Level: slog.LevelWarn}, func(t *testing.T, out string) {
			if out != "" {
				t.Fatalf("info should be filtered at warn level: %q", out)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			New(&buf, tc.cfg).With("component", "gr").Info("hello")
			tc.check(t, strings.TrimSpace(buf.String()))
		})
	}
}
