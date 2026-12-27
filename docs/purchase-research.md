# Phase 2 research: buying tickets on gr.com.ge

Status: **draft from public sources** (T12, 2026-12-26). Written before
production has run for two weeks (the task's start condition) and **without a
logged-in capture**: nothing here comes from logging in, reserving or paying.
Sections marked **TODO (HAR)** need a capture on the owner's own account (see
[Capturing the logged-in flow](#capturing-the-logged-in-flow)). No production
code was written for this task.

Sources, all public, a handful of requests in total:

- the site's JavaScript bundle `https://gr.com.ge/static/js/main.d729d252.js`
  (3.3 MB, a Create React App build). API paths and payload keys below come
  from it, called **observed in code**. Behaviour inferred from them is called
  **inferred**;
- the legal texts the site serves through its content API:
  `GET /api/info-content?type=terms-conditions-en`, `…confidentiality-policy-en`
  and `…compensation-terms-en`;
- one headless page load of the search page, to check the deep link;
- `robots.txt` and the response headers of `/en`;
- third-party guides (cited inline). They are less reliable than the above.

## TL;DR

- **The flow is a plain JSON API behind a login.** Search → reserve seats (a
  10-minute timer) → passengers → `POST /api/ticket-purchase/{id}/{guid}`. That
  call returns a **bank-hosted payment page** (Liberty Bank for Georgia) or a
  3-D Secure challenge. No CAPTCHA library is in the bundle. An **F5 BIG-IP**
  cookie (`TS01…`) shows a WAF in front.
- **Tickets are name-bound.** The passenger's ID / personal number is required
  and checked on board. At most 9 tickets per transaction. Web sales open
  20 days ahead (the terms also say 40) and close 1 hour before departure.
- **The terms have no explicit clause on automated access.** The privacy policy
  "strongly advises" users **not to share their username/password with third
  parties**. Storing users' gr.com.ge credentials therefore goes against the
  site's guidance, even if it isn't explicitly forbidden.
- **Recommendation:**
  - **Do A now** (assisted checkout). The deep link with the date
    (`departureDateFrom`) is verified, and Jarvis's Book link already uses
    it; what's left is the page language and naming the train to pick.
  - **Treat B (auto-hold) as conditional**: only after a HAR capture confirms
    the hold mechanics, a lawyer answers the questions below, and ideally after
    asking Georgian Railway for partner access. Third-party sellers (tkt.ge,
    tre.ge) already sell GR tickets, which suggests partner integrations
    exist (not verified).
  - **Reject C** (full auto-purchase).

## 1. Flow map

### Accounts and auth (observed in code)

| Purpose | Endpoint | Notes |
|---|---|---|
| Login | `POST /api/customers/login` | Form fields `username`, `password`; the response has `token`. |
| Social login | `/api/auth/google`, `/api/auth/facebook`, `/api/auth/google-app/token-redirect?token=` | The privacy policy also lists LinkedIn. |
| Registration | `POST /api/customers/physical`, `/api/customers/legal`; `GET /api/customers/form` | Fields: country, `phone_number`, `email`, `password`; names (EN/RU variants), gender, citizenship, "Personal/Passport N" (a Georgian personal number has 11 digits). |
| Verification codes | `POST /api/verify/{type}`, `/api/verify/check-{type}` | Code sent by SMS or e-mail (the "code_sent" strings). Whether login itself needs an OTP: **TODO (HAR)**. |
| Session | `localStorage.accessToken` → `Authorization: Bearer <token>` on every API call; header `interface-language` | A 401 or 403 clears the token. Token lifetime and refresh: **TODO (HAR)**. |
| Profile | `/api/customers/current`, `/api/users/me`, `/api/customer/active-tickets`, `/api/customer/tickets-history`, `/api/customer/refunded-tickets` | |
| Saved cards | `GET/POST /api/customers/payment-cards`, `/api/customer/payments/cards` | Adding a card redirects to `payment_url`, a bank-hosted tokenisation page. |
| Saved passengers | `GET/POST /api/chosen-passengers` | Lets the account reuse passenger identities. |

### Booking (observed in code; the order is inferred from the UI)

1. **Search**: `POST /api/ticket-search` and `GET /api/schedules/core`, which
   Jarvis already polls; also `POST /api/ticket-search/check`,
   `/api/ticket-search/ride-services/{id}`, `/api/schedules/ride-details/`.
2. **Seat mode** (`seatFormation`): `auto` (the system picks), `select` (pick
   seats on a wagon map, `GET /api/ticket-booking/seats`), or `book` (forced
   when there are more than 9 passengers: a group "statement" booking).
3. **Seat reservation**: `POST /api/ticket-booking/reserve-seat` or
   `reserve-seats`, undone by `cancel-seat-reserve`. The UI starts a
   **10-minute countdown** (`expirationDate = now + 10 minutes`) and sends the
   user back to the home page when it expires. Inferred: a server-side hold of
   about 10 minutes. Whether it's enforced server-side, its exact length, and
   whether it is tied to the account or the session: **TODO (HAR)**.
   The reseller TRE.GE also keeps a selected ticket in the basket for 10
   minutes ([tre.ge](https://tre.ge/en)).
4. **Passengers and prices**: `POST /api/ticket-booking/default`,
   `/api/ticket-booking/recalculate-prices`, `/api/tickets/additional-services`.
5. **Purchase**: `POST /api/ticket-purchase/{id}/{guid}` with
   `{bank_type, payment_card?}`. `bank_type` defaults by country:
   `{GE: "LIBERTY", AM: "AMERIA"}`, i.e. Liberty Bank in Georgia. The response
   takes one of three forms:
   - `data.acs_url` + `data.acs_cer`: the client builds a form and posts it to
     the card issuer's **3-D Secure ACS**;
   - `data.form_submit_payment`: an auto-submitted form to the bank's payment
     page;
   - `data.payment_url`: `window.location.replace(payment_url)`.
6. **Result**: `GET /api/tickets/payment-status/{id}`. Then
   `GET /api/tickets/{id}/pdf`, `/api/tickets/{id}/pass-kit` (Apple Wallet),
   and an SMS (per the terms).
7. **Refunds**: `/api/tickets/calculate-refund`, `/api/tickets/refund`.
8. **Group / legal-entity booking** (the only real long hold):
   `create-statement-booking`, `generate-invoice-booking/{id}/{guid}`,
   `/api/ticket-purchase/booked-statement/payment-volume`, `cancel-statement`.
   Per the terms, the invoice must be paid within 3 working days.

Card data is entered only on the bank's page (Liberty Bank) or the issuer's
3-D Secure page. gr.com.ge only keeps card **tokens** (saved cards).

### Anti-bot and limits

| Signal | Finding |
|---|---|
| CAPTCHA (reCAPTCHA, hCaptcha, Turnstile) | none in the bundle (0 matches) |
| Fingerprinting libraries | none found |
| WAF | `Set-Cookie: TS01430dfa=…` = **F5 BIG-IP ASM / Advanced WAF**, which can do bot defence and JS challenges; no challenge seen on anonymous requests |
| `robots.txt` | `User-agent: * / Disallow:` (allows everything) |
| Rate limits | not documented; Jarvis polls at ≤ 0.5 req/s with no blocks so far |
| Login protection | an admin "user-unblock" endpoint exists → accounts can get blocked (probably after failed logins) |

### Deep link (verified)

```
https://gr.com.ge/en/search?startStationCode=56014&endStationCode=57151&departureDateFrom=2026-12-31&standard_passengers=1
```

One headless page load showed the results for that date, with seats per class.
Other parameters the app reads: `returnDateFrom`, `child_passengers`,
`disabled_passengers`. A specific train can't be preselected. Jarvis's Book
link (`providers/gr.bookURL`) already sends the stations, the date and the
passenger counts. It always uses `/en/`, and the button doesn't say which
train to pick.

### Rules from the terms (`terms-conditions-en`)

- "To purchase an electronic travel document … on the website, you must
  complete the registration process."
- "An individual may purchase a maximum of 9 electronic tickets … in a single
  transaction."
- "Electronic travel documents for trains are sold up to 20 calendar days
  before the train's departure (except in exceptional cases)." The same text
  later says "Advance ticket sales open 40 days before the train departure
  date". Jarvis's date picker allows 40 days; **check which one holds**.
- "The sale of electronic tickets on the web-site shall cease 1 hour prior to
  the train's departure from the initial station."
- "Passengers will be admitted to the train only if traveling with the person
  under whose name the tickets were issued." "The person to whom the ticket(s)
  is/are issued must be present during both the boarding process and
  throughout the journey." The passenger's identity document is checked.
- Refunds: online up to 1 hour before departure (another clause says not less
  than 2 hours); the money goes back only to the paying card within 3 business
  days; commission fees are kept.
- Group "statement" bookings: confirmation by SMS, an invoice paid within 3
  working days, a seat-booking fee of 5 GEL per seat.

### TODO (HAR): what only a logged-in capture can answer

1. Login: is there an OTP or SMS step, the token format and lifetime, refresh?
   Does F5 issue a JS challenge to logged-in or non-browser clients?
2. `reserve-seats`: the request and response payloads; whether the hold is
   server-side, how long it lasts, and whether it's tied to the **account** or
   the **token/session** (another device logged in to the same account — does
   it see the hold?).
3. `ticket-purchase`: are `{id}/{guid}` the booking's ids? Is `payment_url` a
   bank page that works **in a different browser** from the one that created
   the booking? How long does it stay valid?
4. With a saved `payment_card`: does the purchase always return `acs_url`
   (3-D Secure challenge), or does it sometimes charge with no challenge?
5. The timeline after the hold expires: do seats return to sale immediately?
6. Error codes for "seat taken", "hold expired", "too many attempts".

## 2. Terms and legal

**Automated access.** Neither the terms nor the privacy policy says anything
about bots, scripts, scraping or automated purchasing (searched for automat,
robot, software, bot, script, scrap, crawl). `robots.txt` allows all.
Absence ≠ permission: Georgian civil law on contracts, the computer-crime
provisions on unauthorised access, and the WAF all still apply.

**Account sharing.** The privacy policy: "Users are strongly advised against
sharing their username, password, or credential recovery information with
third parties. The Company expressly disclaims liability for any consequences
arising from user disclosure of such information." Option B needs exactly
this: either the user's password, or a token that is just as powerful.

**Resale / buying for others.** No resale clause was found. Tickets are bound
to the purchaser's identity, so Jarvis could only ever buy **for the account
holder** (or passengers they add themselves). Reselling seats is not possible
in practice and must not be offered.

**Data we would handle in B.**

| Data | Where it lives | Our stance |
|---|---|---|
| gr.com.ge username + password, or an access token | would be ours (encrypted) | the highest risk; prefer a token, never log it |
| Personal number / passport number, name, date of birth, gender, citizenship | already in the user's gr.com.ge account ("chosen passengers") | **don't copy**; use the account's saved passengers by id |
| Phone, e-mail | the gr.com.ge account | not needed by us |
| Card number, CVV | the bank's / issuer's pages only | **never touches Jarvis** → no PCI DSS scope. We never proxy, render or script the payment page. |
| The payment link (`payment_url`) | passed through to the user | short-lived; send it once, don't store it |

Jarvis is in Georgia and processes Georgian residents' data, so Georgia's Law
on Personal Data Protection (2023, supervised by the Personal Data Protection
Service) applies. Personal numbers are identifiers that need a lawful basis
and security measures.

**Questions for a lawyer:**

1. Does storing and using a user's gr.com.ge credentials or token **on their
   instruction** (explicit consent) breach the site's terms, or Georgian law on
   unauthorised computer access, given the privacy policy's "advised against
   sharing"?
2. Is automated seat reservation (holding without paying) acceptable, or could
   Georgian Railway treat it as abusing the sales system (blocking seats)?
3. Under the Personal Data Protection law: are we a processor for the user, or
   a separate controller? Do we need a DPA-style notice, a register entry,
   breach notification duties?
4. Liability if a hold or purchase goes wrong (wrong train, double purchase,
   unwanted charge).
5. Is a written partner agreement with Georgian Railway, as tkt.ge and tre.ge
   presumably have, the realistic path for anything beyond A?

## 3. Options

| | A. Assisted checkout | B. Auto-hold + pay link | C. Full auto-purchase |
|---|---|---|---|
| What happens | The alert has a deep link to gr.com.ge with route, date and passengers. The user logs in, picks the train and pays. | When seats appear, Jarvis reserves them on the user's account, starts the purchase and sends the **bank payment link** in Telegram; the user pays (with 3-D Secure) within the hold. | Jarvis pays with a saved card, without the user. |
| Feasibility | **High.** The deep link with date is verified today. | **Medium, unconfirmed.** It depends on the HAR answers (hold length, whether the payment link works from another browser). | **Low.** The purchase answer includes a 3-D Secure (`acs_url`) path; cardholder authentication can't be done by us. |
| UX gain | Saves about 5 taps; the user still races other buyers. | It removes the race: the seat is held while the user opens the link. A 10-minute window is tight but workable from a Telegram alert. | The best, if it were allowed. |
| Risk | ≈ none. | High: credential custody, terms/privacy guidance, WAF blocking the server IP, holding seats people then don't pay for. | Unacceptable: spending a user's money without them; chargebacks; strong customer authentication rules; it would need a merchant-initiated-payment agreement we can't have. |
| Effort | S (½–1 day) | L (2–4 weeks + legal), plus ongoing upkeep against API changes | — |

**Technical approach.**

| | Direct HTTP (Go client) | Headless browser (Playwright sidecar) |
|---|---|---|
| Fit | The API is JSON with a Bearer token, the same style Jarvis already uses for search | Logs in and clicks like a user |
| Robustness to change | Breaks when payloads change; fixtures make that visible | Breaks when the UI changes, which is more often than the API |
| Anti-bot | F5 may flag non-browser clients (TLS/JA3 fingerprint, missing JS cookie) | Handles JS challenges |
| Cost on the VPS | ≈ 0 | +300–700 MB RAM per browser; CX22 (4 GB) is enough for one serial worker |
| Recommendation | **First choice for B**: replay only the 3–4 needed calls, at most 1 in flight | fallback if F5 blocks plain HTTP |

## 4. Security design for B

1. **Credentials vault (envelope encryption).**
   - Prefer storing the gr.com.ge **access token**, refreshing it while it's
     valid. Fall back to username + password only if tokens are short-lived.
     Never store card data or ID numbers.
   - Per user, a random 256-bit data key encrypts the secret with
     AES-256-GCM. The data key is wrapped by a **key-encryption key (KEK)
     kept outside the database**: a file at `/run/secrets/jarvis_kek`
     (root-only, mounted read-only into the container). It is **not** in
     `.env`, not in Postgres, and not in backups.
   - The table `purchase_credentials(user_id, wrapped_dek, nonce, ciphertext,
     created_at, last_used_at)`. Losing the KEK means users re-link, which is
     acceptable.
   - Decrypt only inside the purchase worker, right before use. Zero the
     memory after; never log; never return it through the API.
   - Rotating the KEK: rewrap every data key in one migration job.
2. **Consent.**
   - Explicit opt-in in the Mini App with plain text: what Jarvis does, that
     it uses your gr.com.ge account, that the site advises against sharing
     credentials, that the seat is held for about 10 minutes, and that you pay
     yourself.
   - Per watch: an "auto-hold" toggle, maximum price, number of passengers
     (1–9, from the account's saved passengers), class.
   - One tap to revoke, which **deletes** the credentials. Ban or account
     deletion deletes them too.
3. **Audit.** Every link, unlink, hold attempt, hold success or failure, and
   payment link sent goes in `audit_log` (actor = the user, or `system` for
   the worker). A notification to the user for every hold. A daily summary in
   the admin panel.
4. **Kill switch.**
   - `app_settings purchase.enabled` (global, off by default) plus
     `purchase.max_holds_per_hour`, editable in Admin → Settings and audited.
   - It trips itself off on an error spike: 5 failed holds in a row, any WAF
     block, any 403 on login. The admin gets a Telegram message.
   - Per-user disable from the admin user drawer.
5. **Abuse limits.**
   - At most 1 active hold per watch, and 1 per user at a time.
   - No retry loops after a hold expires unpaid: the watch goes back to alerts
     only, to avoid blocking seats.
   - Holds are made only from the scheduler's leader, in series, with the
     existing per-provider rate limiter.

## 5. Recommendation and tasks

1. **Ship A now**, independently of the rest (T13).
2. **Collect the facts B depends on**: a HAR capture (T14, done by the owner),
   and in parallel the legal questions plus a message to Georgian Railway
   about partner/API access (T15).
3. **Build B only if** T14 confirms that the hold is server-side, about 10
   minutes or longer, and that the payment link is usable from another
   browser, **and** T15 gives no red flags. Then T16–T18, behind the kill
   switch, as a beta for a few users.
4. **Don't build C.**

### T13 — Assisted checkout (deep link)

- **Goal:** every alert and train card opens gr.com.ge on the right date, with
  the right number of passengers.
- **Scope:**
  - `providers/gr.bookURL` already has the date and passenger counts; add
    `/{lang}/` in the path from the reader's language.
  - Book buttons in alerts and in the Mini App say which train to pick
    ("N812 17:10").
  - Fix the 20- vs 40-day sales window in `DateRange` after checking
    gr.com.ge's real limit.
- **Acceptance:** a fixture test for the URL; a manual check that the link
  opens the results for that date.

### T14 — Logged-in flow capture (owner, manual)

- **Goal:** answer the TODO (HAR) list in section 1.
- **Scope:**
  - Follow [Capturing the logged-in flow](#capturing-the-logged-in-flow) on
    the owner's account with one cheap, refundable ticket.
  - Update this document.
  - Commit only redacted excerpts.
- **Acceptance:** every TODO (HAR) item is answered or marked "not
  determinable"; the refund is confirmed.

### T15 — Legal review and Georgian Railway contact

- **Goal:** a go/no-go for B.
- **Scope:**
  - Get the lawyer's answers to the five questions in section 2.
  - E-mail Georgian Railway (callcenter@railway.ge / GRbooking@railway.ge)
    asking about partner/API access and whether automated holds on users'
    own accounts are acceptable.
- **Acceptance:** written answers stored privately; the decision recorded in
  this document.

### T16 — Credentials vault + consent (only if T14 and T15 are go)

- **Scope:**
  - The `purchase_credentials` migration.
  - A KEK file plus envelope encryption in `internal/vault`, with tests using
    a test KEK.
  - Link/unlink in Mini App Settings with the consent text (en/ru/ka); delete
    on revoke, ban and account deletion.
  - Audit entries.
- **Acceptance:**
  - No plaintext secret in the database or the logs; checked by a test that
    greps the logs.
  - Restoring a backup without the KEK can't decrypt.
  - Unlinking deletes the row.

### T17 — Auto-hold worker

- **Scope:**
  - A `purchase` component under the leader.
  - When a watch with auto-hold becomes available: log in or refresh, reserve
    seats (using the account's saved passengers), start the purchase, send the
    bank `payment_url` with a countdown in Telegram, then follow up with
    `payment-status`.
  - Fixtures from T14 (redacted); HTTP replay first.
- **Acceptance:**
  - Fixture tests for success, seat taken, hold expired and a WAF block.
  - One supervised real run on the owner's account (then refunded).

### T18 — Kill switch, limits, monitoring

- **Scope:**
  - The `purchase.*` settings and the auto-trip.
  - Admin dashboard cards: holds today, conversions, failures.
  - Per-user disable.
  - A runbook section.
- **Acceptance:**
  - Tripping the switch stops new holds within 30 s (the settings TTL).
  - Every hold is in audit and visible to the user.

## Capturing the logged-in flow

For T14, on **your own** account, with minimal traffic:

1. Pick a cheap train (for example a short regional segment) with a date far
   enough ahead that the ticket can be refunded (more than 2 hours before
   departure).
2. Chrome → DevTools → **Network**. Tick **Preserve log**, filter **Fetch/XHR**.
3. Log in → search → choose the seat mode (try both "automatic" and "select")
   → passengers → **stop** on the payment page once to see if the hold
   expires (wait 11 minutes and retry). Then repeat and pay. Watch the
   ticket's PDF and SMS arrive, then refund it in your profile.
4. In a second browser (or an incognito window), logged in to the same
   account, open the profile while a hold is active (does it show?), and
   open the `payment_url` there (does it work?).
5. Export: right-click → **Save all as HAR (sanitized)**.
6. **Redact before sharing.** Remove `Authorization` headers, cookies,
   `token`/`accessToken` values, the password, personal number, names, phone,
   e-mail, card details, `acs_cer`, and payment URLs' query strings. A
   `jq`-based script for this can be part of T14. Never commit the raw HAR;
   commit only redacted request/response excerpts under `docs/` or as test
   fixtures.

## Sources

- gr.com.ge JS bundle: `https://gr.com.ge/static/js/main.d729d252.js` (2026-12-26)
- Terms: `https://gr.com.ge/api/info-content?type=terms-conditions-en`
- Privacy policy: `https://gr.com.ge/api/info-content?type=confidentiality-policy-en`
- Compensation terms: `https://gr.com.ge/api/info-content?type=compensation-terms-en`
- `https://gr.com.ge/robots.txt`; response headers of `https://gr.com.ge/en`
- [madloba.info — How do you buy a train ticket online in Georgia?](https://madloba.info/en/faq/intercity-transport/buy-train-tickets-online-in-georgia/)
- [tkt.ge railway](https://tkt.ge/en/railway), [TRE.GE](https://tre.ge/en): third-party sellers of GR tickets (refund tiers; TRE.GE's 10-minute basket)
