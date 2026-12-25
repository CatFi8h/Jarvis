# T12 — Phase 2 research: buying tickets on gr.com.ge (no implementation)

## Goal
Find out whether and how Jarvis can buy (or hold) tickets for a user when seats
appear, and propose a design. Output: `docs/purchase-research.md`. Write no
production code.

## Start only when
T01–T11 are done and production has been stable for at least 2 weeks.

## Questions to answer
1. **Flow map**: with the browser devtools / a HAR capture on a real account,
   document every step: login (method, tokens, cookies, captcha?), seat/class
   selection, passenger details (ID/passport fields), order creation, any
   **reservation hold** and how long it lasts, payment provider + redirect,
   3-D Secure, confirmation and ticket delivery (email/PDF/QR). List the
   endpoints, payloads and anti-bot measures (Cloudflare, reCAPTCHA, rate limits,
   device fingerprinting).
2. **Terms & legal**: read gr.com.ge terms of use and privacy policy; note
   anything on automated access, resale and account sharing. Note the data we
   would handle (passport numbers, card data → we must **not** store card
   data; PCI scope). Flag questions for a lawyer.
3. **Options** (rate feasibility, user experience, risk, effort):
   - A. **Assisted checkout**: alert → deep link that opens gr.com.ge
     pre-filled for that train/date (whatever the site allows); the user
     finishes. Lowest risk.
   - B. **Auto-hold**: the bot uses the user's gr.com.ge session (or
     credentials stored encrypted) to create an order/hold, then the user pays
     in the Mini App/browser before the hold expires.
   - C. **Full auto-purchase**: only possible if payment works without the
     cardholder (saved card without 3DS) — likely not possible or not
     acceptable; explain why.
   - Technical approach per option: direct HTTP replay vs headless browser
     (Playwright in a sidecar container on the VPS), cost, fragility.
4. **Security design** for B: credential storage (envelope encryption with a
   key outside the DB), per-user consent, audit, kill switch in admin.
5. **Recommendation** + a task breakdown in the same format as T01–T11.

## Rules
- Use only your own account and real but cancellable / refundable bookings.
  Keep traffic minimal.
- Commit no captured cookies, tokens or personal data; redact HAR excerpts.
