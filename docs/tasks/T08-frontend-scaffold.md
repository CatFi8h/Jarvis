# T08 — Frontend scaffold (React + TypeScript SPA)

## Goal
A production-grade SPA skeleton that runs inside Telegram and in a normal
browser, embedded in the Go binary. Pages come in T09/T10.

## Stack (fixed)
Vite + React 19 + TypeScript (strict), React Router, TanStack Query, Tailwind
CSS + shadcn/ui, Apache ECharts (`echarts` + a small typed wrapper component),
i18next + react-i18next (en/ru/ka, lazy-loaded JSON), `@telegram-apps/sdk-react`,
`openapi-typescript` + `openapi-fetch` for the typed client. Vitest + Testing
Library; ESLint + Prettier. Package manager: pnpm.

## Scope
1. `web/` project with scripts `dev`, `build`, `lint`, `test`, `typecheck`,
   `gen:api` (from `../api/openapi.yaml` → `src/api/schema.d.ts`).
2. API client wrapper: base `/api/v1`; inside Telegram it adds `Authorization:
   tma <initData>`, otherwise it relies on the cookie and sends `X-CSRF-Token`
   from the `jarvis_csrf` cookie; maps the error shape to typed errors; 401 →
   redirect to `/login` (web only).
3. Platform detection + Telegram integration: `ready()`, `expand()`, theme
   params → CSS variables mapped onto the Tailwind/shadcn tokens (so the UI
   follows Telegram light/dark), back button tied to router history, safe-area
   insets, haptic feedback helper. In a browser: own light/dark toggle (system
   default).
4. Layout: mobile-first shell with bottom tab bar (Search, Watches, Alerts,
   Settings) inside Telegram; top nav + wider container on desktop.
   Placeholder pages. Admin route `/admin/*` lazy-loaded (empty shell),
   visible only when `me.role === 'admin'`.
5. i18n: en (source), ru, ka files; language from `me.lang` → Telegram
   `language_code` → browser; switcher in Settings calls `PATCH /me`. Dates are
   formatted with `Intl` in Asia/Tbilisi. A Georgian font stack that renders
   Mkhedruli well (e.g. Noto Sans Georgian via `@fontsource`).
6. Go side `internal/webui`: `//go:embed dist` (build output copied/placed so
   embed works), SPA fallback (unknown non-`/api` paths → index.html),
   `Cache-Control: immutable` for hashed assets, `no-cache` for index.html. A
   dev mode where Vite proxies `/api` to `:8090`.
7. Build integration: Dockerfile gets a `node` stage (`pnpm build`) before the
   Go build; `make web`, `make web-check` (lint, typecheck, test); CI job.
8. Remove `internal/webapp/static` once the SPA shell is served (keep the
   Mini App working: the shell must at least list watches, so wire the Watches
   page to the real API as a smoke test).

## Acceptance criteria
- `docker compose up --build` serves the SPA at `/`; deep links like
  `/watches/5` reload correctly.
- Opening the Mini App in Telegram (iOS/Android/Desktop): theme matches, back
  button works, Watches lists the user's real watches.
- Browser without login → `/login` placeholder.
- Lighthouse mobile performance ≥ 90 on the shell; initial JS ≤ 200 KB gzip
  (ECharts and admin are lazy-loaded).
- `make web-check` green in CI.
