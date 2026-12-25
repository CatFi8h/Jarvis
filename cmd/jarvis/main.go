// jarvis-bot is a single Telegram bot that drives several independent parsers.
// Each parser runs its own poll loop and owns a set of namespaced commands
// (/nike_start, /gr_check, …). One bot token allows exactly one getUpdates
// listener, so the process runs one Telegram listener that routes commands to
// the addressed parser, while a shared subscriber registry lets each chat opt in
// to whichever parsers it wants and receive that parser's messages only.
//
// main is just the entrypoint: load .env, read and validate the config once
// (internal/platform/config), set up logging, then hand over to internal/bot.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/joho/godotenv"

	"jarvis-bot/internal/bot"
	"jarvis-bot/internal/platform/config"
	platformlog "jarvis-bot/internal/platform/log"
)

func main() {
	_ = godotenv.Load() // optional; real env vars win over .env

	cfg, err := config.FromEnv()
	if err != nil {
		// Logging isn't configured yet (LOG_* may be what's broken).
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	log := platformlog.Setup(cfg.Log).With("component", "jarvis")

	b, err := bot.New(cfg)
	if err != nil {
		log.Error("startup failed", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	b.Run(ctx)
	log.Info("shutting down")
}
