# T09 — User UI: search, watches, charts, alerts, settings, web login

## Goal
A polished user experience that replaces the old Mini App and is just as
usable in a browser.

## Design direction
Clean, calm, mobile-first. Use shadcn components, 8-pt spacing, one accent
color plus semantic green/amber/red for seats (available / few / none). Skeleton
loaders, not spinners. Every list has an empty state with a call to action.
Motion: subtle (150–200 ms). All texts through i18n; check that Georgian
strings (longer) don't break layouts.

## Pages
1. **Search** (`/`): direction toggle (Tbilisi → Batumi / Batumi → Tbilisi with a
   swap button), a horizontal date strip (14 days) + calendar popover limited
   to `meta` date range. Train cards: number, departure → arrival, duration,
   seat-class chips with counts + lowest price, "on sale soon" badge for
   schedule-only trains, "watched" badge. Card action: **Watch** (creates a
   watch; haptic + toast) / **Book** (gr.com.ge link) when seats exist.
2. **Watches** (`/watches`): cards grouped by date, with a status pill
   (watching / seats available / expired / paused), last checked time, a mini
   sparkline of total free seats, and actions: check now, pause/mute, delete
   (confirm). Quota indicator "3 / 5 watches".
3. **Watch detail** (`/watches/:id`): header with train info; an ECharts
   **step-line timeline** of free seats per class over time
   (`/watches/{id}/history`), with zoom/brush and tooltip; event markers for
   alerts sent; poll freshness.
4. **Availability heatmap** (tab on Search or `/explore`): date × train matrix
   coloured by free seats (`/availability`), click a cell → that day's search.
5. **Alerts** (`/alerts`): notification history with the alert content and
   links.
6. **Settings**: language, heartbeat on/off, mute all, theme (web), logout (web),
   "Open in Telegram" deep link (web).
7. **Web landing + login** (`/login`, shown on web when signed out): short hero
   explaining the service (3 feature points, a screenshot), the Telegram Login
   Widget (bot username from `meta`), and a "Open in Telegram" button.

## Technical notes
- TanStack Query: `staleTime` 30 s for trains, watches refetch every 60 s while
  the page is visible; optimistic updates for pause/mute/delete.
- Chart wrapper: lazy-load ECharts, themed from CSS variables, respects dark
  mode, `aria-label` + a text summary for accessibility.
- Forms validate on the client but always show server errors (quota_exceeded,
  validation) inline.

## Acceptance criteria
- All old Mini App features are covered (pick direction/date/train, watch,
  list, check, stop, book) — verify against the deleted `app.js`.
- Works at 360 px width and on desktop ≥ 1280 px; no layout breaks in ka/ru.
- Vitest component tests: train card states, watch card actions, chart wrapper
  renders with fixture data, i18n key completeness (en/ru/ka have identical
  key sets).
- Screenshots (Telegram light, Telegram dark, desktop) attached to the PR.
