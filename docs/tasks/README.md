# Task pack: Jarvis platform, Phase 1 (+ Phase 2 research)

Target design: [`../architecture.md`](../architecture.md). Run the tasks
**strictly in order**; each one leaves the bot working.

| # | Task | Depends on | Size |
|---|---|---|---|
| T01 | [Baseline: layout, config, slog, CI](T01-baseline.md) | — | S |
| T02 | [Postgres foundation](T02-postgres-foundation.md) | T01 | M |
| T03 | [Repositories + JSON import](T03-repositories-and-import.md) | T02 | M |
| T04 | [Generic watch framework](T04-watch-framework.md) | T03 | L |
| T05 | [Notifications, bot, i18n, leader lock](T05-notifications-and-bot.md) | T04 | M |
| T06 | [Auth, sessions, roles, quotas](T06-auth-users-quotas.md) | T03 | M |
| T07 | [REST API v1 + OpenAPI](T07-api-v1.md) | T04, T06 | L |
| T08 | [Frontend scaffold](T08-frontend-scaffold.md) | T07 | M |
| T09 | [User UI + charts](T09-user-ui.md) | T08 | L |
| T10 | [Admin panel](T10-admin-panel.md) | T08 | M |
| T11 | [Deployment & ops](T11-deployment-ops.md) | T09, T10 | M |
| T12 | [Purchase research (Phase 2)](T12-purchase-research.md) | T11 + 2 weeks stable | M |

## Handing a task to the Engineer agent

Paste this prompt and change the task number:

```
You are the Engineer on the jarvis-bot repo. Implement task T0N.

Read first, in order: AGENTS.md, docs/architecture.md,
docs/tasks/00-engineer-brief.md, docs/tasks/T0N-*.md.

Work on branch task/T0N-<short-name>. Do only this task's scope. Meet every
acceptance criterion and the brief's Definition of Done. Run the build, vet,
tests and lint before finishing. If something in the task conflicts with the
code or is unclear, stop and ask instead of guessing. At the end, report:
the files changed, how you verified each acceptance criterion (commands +
output), and any deviations or follow-ups.
```

Review each PR against its task file before starting the next one.
