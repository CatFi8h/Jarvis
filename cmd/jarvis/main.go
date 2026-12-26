// jarvis-bot is a single Telegram bot that drives several independent parsers.
// Each parser runs its own poll loop and owns a set of namespaced commands
// (/nike_start, /gr_check, …). One bot token allows exactly one getUpdates
// listener, so the process runs one Telegram listener that routes commands to
// the addressed parser, while a shared subscriber registry lets each chat opt in
// to whichever parsers it wants and receive that parser's messages only.
//
// main is just the entrypoint: load .env, read and validate the config once
// (internal/platform/config), set up logging, then run a subcommand:
//
//	jarvis [serve]                  connect to Postgres, migrate (MIGRATE_ON_START), run the bot
//	jarvis migrate up|down|status   manage the schema without starting the bot
//	jarvis import-json [flags]      one-time move of the old JSON state into Postgres
//	jarvis seed-dev [flags]         fill a local dev database with fake data (admin panel)
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"

	"jarvis-bot/internal/bot"
	"jarvis-bot/internal/devseed"
	"jarvis-bot/internal/importjson"
	"jarvis-bot/internal/platform/config"
	"jarvis-bot/internal/platform/db"
	platformlog "jarvis-bot/internal/platform/log"
	"jarvis-bot/internal/store"
)

const usage = `usage:
  jarvis [serve]                  run the bot (default)
  jarvis migrate up|down|status   manage the database schema
  jarvis import-json [--subscribers FILE] [--searches FILE] [--dry-run]
                                  import subscribers.json / gr_searches.json
  jarvis seed-dev [--users N] [--db NAME]
                                  wipe + fill a local dev database (default jarvis_dev,
                                  next to DATABASE_URL's) and time the admin queries`

func main() {
	_ = godotenv.Load() // optional; real env vars win over .env

	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}

	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "migrate":
		err = migrate(args)
	case "import-json":
		err = importJSON(args)
	case "seed-dev":
		err = seedDev(args)
	case "help", "-h", "--help":
		fmt.Println(usage)
		return
	default:
		err = fmt.Errorf("unknown command %q\n%s", cmd, usage)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func serve() error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err // logging isn't configured yet (LOG_* may be what's broken)
	}
	log := platformlog.Setup(cfg.Log).With("component", "jarvis")
	for _, msg := range cfg.Ignored {
		log.Warn("ignored env var: " + msg)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer pool.Close()
	if cfg.DB.MigrateOnStart {
		if err := migrateUp(ctx, log, pool); err != nil {
			return err
		}
	}

	b, err := bot.New(cfg, pool)
	if err != nil {
		return err
	}
	b.Run(ctx)
	log.Info("shutting down")
	return nil
}

func migrateUp(ctx context.Context, log *slog.Logger, pool *pgxpool.Pool) error {
	sqlDB := db.SQL(pool)
	defer sqlDB.Close()
	n, err := store.MigrateUp(ctx, sqlDB)
	if err != nil {
		return err
	}
	log.Info("migrations applied", "count", n)
	return nil
}

func migrate(args []string) error {
	if len(args) != 1 {
		return errors.New(usage)
	}
	switch args[0] {
	case "up", "down", "status":
	default:
		return fmt.Errorf("unknown migrate command %q\n%s", args[0], usage)
	}
	cfg, err := config.MigrateFromEnv()
	if err != nil {
		return err
	}
	log := platformlog.Setup(cfg.Log).With("component", "migrate")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	pool, err := db.Open(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer pool.Close()
	sqlDB := db.SQL(pool)
	defer sqlDB.Close()

	switch args[0] {
	case "up":
		n, err := store.MigrateUp(ctx, sqlDB)
		if err != nil {
			return err
		}
		log.Info("migrations applied", "count", n)
	case "down":
		if err := store.MigrateDown(ctx, sqlDB); err != nil {
			return err
		}
		log.Info("rolled back one migration")
	case "status":
		st, err := store.Status(ctx, sqlDB)
		if err != nil {
			return err
		}
		return store.WriteStatus(os.Stdout, st)
	}
	return nil
}

func importJSON(args []string) error {
	fs := flag.NewFlagSet("import-json", flag.ContinueOnError)
	subs := fs.String("subscribers", "data/subscribers.json", "legacy subscriber registry (\"\" to skip)")
	searches := fs.String("searches", "data/gr_searches.json", "legacy GR searches (\"\" to skip)")
	dryRun := fs.Bool("dry-run", false, "show what would be imported, write nothing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.MigrateFromEnv()
	if err != nil {
		return err
	}
	log := platformlog.Setup(cfg.Log).With("component", "import")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	pool, err := db.Open(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer pool.Close()
	// The schema must exist; migrating here makes a fresh DB importable in one step.
	if err := migrateUp(ctx, log, pool); err != nil {
		return err
	}
	sum, err := importjson.Run(ctx, pool, importjson.Options{
		SubscribersFile: *subs,
		SearchesFile:    *searches,
		DryRun:          *dryRun,
		Today:           time.Now().In(tbilisi()).Format("2006-01-02"),
	})
	if err != nil {
		return err
	}
	sum.Print(os.Stdout)
	return nil
}

func seedDev(args []string) error {
	fs := flag.NewFlagSet("seed-dev", flag.ContinueOnError)
	users := fs.Int("users", 10_000, "fake users to create")
	name := fs.String("db", "jarvis_dev", "dev database (must end in _dev; wiped first)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.MigrateFromEnv()
	if err != nil {
		return err
	}
	platformlog.Setup(cfg.Log)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	return devseed.Run(ctx, cfg.DB.URL, devseed.Options{Users: *users, Database: *name, Out: os.Stdout})
}

// tbilisi is GR's business time zone (dates of searches are local dates).
func tbilisi() *time.Location {
	loc, err := time.LoadLocation("Asia/Tbilisi")
	if err != nil {
		return time.FixedZone("GET", 4*60*60) // UTC+4, no DST
	}
	return loc
}
