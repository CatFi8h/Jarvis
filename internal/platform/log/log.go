// Package log sets up the process-wide log/slog logger. Output goes to stderr
// as human-readable text by default (local runs, run.sh's log file) or as JSON
// (LOG_FORMAT=json) for log shippers. Components add their own
// "component" attribute via For, so lines can be filtered per package without
// string prefixes like the old "[gr]".
package log

import (
	"io"
	"log/slog"
	"os"

	"jarvis-bot/internal/platform/config"
)

// Setup builds the logger described by c, installs it as slog's default and
// returns it.
func Setup(c config.Log) *slog.Logger {
	l := New(os.Stderr, c)
	slog.SetDefault(l)
	return l
}

// New builds a logger writing to w (separate from Setup for tests).
func New(w io.Writer, c config.Log) *slog.Logger {
	opts := &slog.HandlerOptions{Level: c.Level}
	if c.Format == "json" {
		return slog.New(slog.NewJSONHandler(w, opts))
	}
	return slog.New(slog.NewTextHandler(w, opts))
}

// For returns the default logger tagged with component=name. It is resolved
// on each call, so packages can use it from code that runs before Setup (and
// in tests) without holding a stale logger.
func For(name string) *slog.Logger {
	return slog.Default().With("component", name)
}
