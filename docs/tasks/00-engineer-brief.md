# Engineer brief (read before every task)

You are the Engineer implementing the Jarvis platform one task at a time. The
Architect wrote `docs/architecture.md` (target design) and the task files
`docs/tasks/T01…T12`. Do **only** the task you were given; the others show
where things are going, so don't build them early.

## How to work

1. Read `AGENTS.md`, `docs/architecture.md`, this brief, then your task file.
2. Read the code the task names before changing it. Reuse existing functions
   (they are named in each task); don't rewrite working logic without a reason.
3. Make a branch `task/TNN-short-name`; open one PR per task.
4. Keep the bot working at the end of every task: `go build ./... && go vet ./...
   && go test ./...` (and `make web-check` once `web/` exists) must pass.
5. If the task is ambiguous or conflicts with the code, stop and ask the
   Architect instead of guessing. Write down any deviation in the PR description.

## Conventions (on top of AGENTS.md)

- Go 1.26, stdlib-first. Allowed new Go deps: `github.com/jackc/pgx/v5`,
  `github.com/pressly/goose/v3`, `sqlc` (codegen tool only). Anything else needs
  a one-line reason in the PR.
- Logging: `log/slog` (JSON in prod, text in dev); attributes not
  `fmt.Sprintf`; package as `component` attribute. Never log tokens, initData,
  cookies or session ids.
- Config: everything comes from env through `internal/platform/config`. A new
  var goes into the config struct, `.env.example` (with a comment) and the docs.
- Errors: wrap with `%w` and context; handlers map to the
  `{"error":{"code","message"}}` shape.
- Context: every blocking call takes `ctx`; shutdown on SIGINT/SIGTERM must
  finish in under 10 s.
- DB: SQL lives in `internal/store/queries/*.sql` (sqlc). Migrations are
  forward-only goose files `internal/store/migrations/NNNN_name.sql`. Never edit
  a merged migration.
- Time: store `timestamptz` (UTC); GR business dates are `date` in
  Asia/Tbilisi. Direction tokens `tb`/`bt`, station codes as in AGENTS.md.
- Tests: table-driven; use fixtures in `testdata/` (never hit live gr.com.ge or
  Telegram in tests). DB tests use `TEST_DATABASE_URL` and call `t.Skip` when
  it's unset; CI provides a Postgres service.
- Frontend: TypeScript strict, ESLint + Prettier, no `any` in app code. All
  user-visible strings go through i18next (`en`, `ru`, `ka`); English is the
  source, and ru/ka may be machine-translated first but must have every key.
- Security: never trust a user id from a request body. Authz checks happen in
  handlers/repos (`WHERE user_id = $1`). Secrets are only in `.env`.
- Docs: update `AGENTS.md` (layout, flows, config) and `README.md` when you
  change them. Keep the top-of-file package comments that explain *why*.

## Definition of done (every task)

- [ ] Acceptance criteria in the task file are met and shown (test output,
      screenshot, or curl transcript in the PR).
- [ ] Build, vet, tests and lint are green locally and in CI.
- [ ] No secrets or runtime data committed (`.env`, `data/`, dumps).
- [ ] Docs updated; `.env.example` updated for new config.
- [ ] PR description: what changed, how to verify, any deviations or follow-ups.
