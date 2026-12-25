# T01 — Baseline: layout, config, slog, CI

## Goal
Prepare the repo for the platform without changing what the bot does: a `cmd/`
entrypoint, typed config, structured logging, Makefile and CI.

## Context
- `main.go` loads `.env` and runs `bot.New()`; env is read all over the place
  (`internal/bot/bot.go`, `internal/gr/gr.go` `loadConfig`, `internal/nike`).
- Logs use the std `log` package with `[webapp]`-style prefixes.
- There's no CI.

## Scope
1. Move the entrypoint to `cmd/jarvis/main.go`; root `main.go` is removed.
   Update `Dockerfile`, `run.sh` and the docs (`go build ./cmd/jarvis`).
2. `internal/platform/config`: a `Config` struct with nested sections (`Telegram`,
   `WebApp`, `GR`, `Nike`, `Log`) loaded once from env (`godotenv` stays), with
   defaults and validation that reports **all** errors at once. Packages take
   their section as a constructor argument instead of calling `os.Getenv`.
   Keep every existing env var name and meaning.
3. `internal/platform/log`: a `slog` setup with `LOG_FORMAT=json|text` (default
   text) and `LOG_LEVEL`. Replace `log.Printf` everywhere; use a `component` attr.
4. `Makefile`: `build`, `test`, `vet`, `lint` (golangci-lint), `run`, `docker`.
5. `.golangci.yml` (govet, staticcheck, errcheck, ineffassign, unused, gofmt).
6. `.github/workflows/ci.yml`: on PR/push, Go 1.26, `make vet test lint build`.
   Cache modules.

## Out of scope
Database, new features, frontend.

## Reuse
`envOr` (`internal/bot/bot.go`), `env`/`envDur`/`loadConfig` (`internal/gr/gr.go`)
— fold into the config package, keeping their default values.

## Acceptance criteria
- `go run ./cmd/jarvis` behaves exactly like before (same commands and alerts).
- A missing `TELEGRAM_BOT_TOKEN` gives a single clear error listing what's missing.
- No `os.Getenv` outside `internal/platform/config` (check with grep).
- CI is green on the PR.
- Unit tests for config parsing: defaults, overrides, invalid duration.
