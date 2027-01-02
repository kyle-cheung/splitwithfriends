# API Reference & Security Model

All API routes live under `/api/v1`. A live OpenAPI 3.1.0 schema is served at `GET /api/v1/openapi.json` ([`internal/api/openapi.go`](../internal/api/openapi.go)).

## Auth & Trust Boundaries

Implemented in [`internal/auth/auth.go`](../internal/auth/auth.go) and [`internal/api/middleware.go`](../internal/api/middleware.go):

| Mechanism | Transport | Storage | Mutating Protection | Privileges |
| :--- | :--- | :--- | :--- | :--- |
| **Web Session** | `swf_session` cookie (`HttpOnly`, `SameSite=Lax`, `Secure` in prod/HTTPS) | SHA-256 `token_hash` in `sessions` (30-day TTL) | `X-CSRF-Token` header verified via `subtle.ConstantTimeCompare` on `POST`/`PUT`/`PATCH`/`DELETE` | Full user session (all scopes + session-only endpoints) |
| **Agent / CLI Bearer Token** | `Authorization: Bearer swf_<token>` | SHA-256 `token_hash` in `api_tokens` (plaintext shown once at creation) | Scope-checked per route (`INSUFFICIENT_SCOPE`); revocable via `revoked_at` | Least-privilege scopes only; **blocked** from session-only endpoints (`403 SESSION_REQUIRED`) |

### Supported API Token Scopes
`read:groups`, `read:balances`, `write:expenses`, `write:settlements`, `manage:invites`, `manage:groups`.

### Session-Only Endpoints (`RequireSession`)
Bearer tokens are strictly forbidden on:
- `PATCH /api/v1/auth/me` (profile & payout handle updates)
- `GET/POST /api/v1/tokens`, `DELETE /api/v1/tokens/{id}` (token lifecycle)
- `POST /api/v1/join/{token}` (joining groups / claiming seats)
- `POST /api/v1/shared/{token}/join` (joining the expense's group through a bill link, by claiming a seat or as a new member)
- `/api/v1/receipt-handoffs*` (`POST`, `GET`, `GET /image`, `DELETE` — desktop phone-camera handoff mailbox)

### Idempotency (`internal/api/idempotency.go`)
`WithIdempotency` wraps key creation and action routes (`POST /groups`, `POST /groups/{id}/members`, `POST /groups/{id}/invites/rotate`, `POST /groups/{id}/expenses`, `POST /groups/{id}/expenses/itemized`, `POST /groups/{id}/settlements`, `POST /receipts/create-expense`, `POST /expenses/{id}/items`, `POST /expenses/{id}/share-link`, `PUT /expenses/{id}/claims`):
- Triggered when `Idempotency-Key` header is present (max 256 chars).
- Keyed by `(key, user_id)` in `idempotency_keys`; stores `(method, path, response_code, response_body)` for all `< 500` responses except `401` and `403`. Those are authorization refusals that wrote nothing, so a caller that fixes its credentials or scopes (for example adding `manage:invites` for `create_share_token`) can retry with the same key.
- Reusing a key on a different method/path returns `409 IDEMPOTENCY_CONFLICT`.
- Replays return the cached status/body with header `X-Idempotent-Replay: true`.
- Membership is verified before cache lookups. The group and expense POST routes require full group membership. `PUT /api/v1/expenses/{id}/claims` accepts full group membership or an active grant for that expense. The batch route rejects a cached success if the caller now occupies a different seat or would see full-group data as a guest. Concurrent requests sharing `(key, user_id)` serialize.

## Security Hardening Checklist

Verified by [`internal/api/security_hardening_test.go`](../internal/api/security_hardening_test.go), [`internal/api/expenses_settlements_test.go`](../internal/api/expenses_settlements_test.go), [`internal/api/ledger_model_test.go`](../internal/api/ledger_model_test.go), and [`internal/api/itemized_test.go`](../internal/api/itemized_test.go):

1. **IDOR Prevention & `expense_only` Scope Isolation:**
   - Every group, member, expense, expense-history, item CRUD, extra-charge edit, share-link generation, settlement, balance, and digest endpoint verifies the caller is a current **full group member** (`group_members.access_scope = 'group'`; `403 FORBIDDEN` if non-member or `expense_only`, `404 NOT_FOUND` if nonexistent). On `GET /api/v1/groups/{id}/expenses/{expenseId}/history`, full group membership (`access_scope = 'group'`) in `{id}` is verified **first** before querying the expense, and cross-group `expenseId` mismatches return `404 NOT_FOUND` so callers cannot probe expenses in other groups. Group deletion and role changes additionally require `role == 'owner'`.
   - **Bill links join the group (`expenses.share_token`):** A bill link grants the same access as an invite. `POST /api/v1/shared/{token}/join` gives the caller `access_scope = 'group'`, whether they claim any unclaimed seat from `claimable_member_ids` (every unclaimed seat in the group, including seats with activity on other expenses) or join as a new seat; full group members are unchanged. No new `expense_only` members are created. The anonymous `GET /api/v1/shared/{token}` still exposes only that bill: its items, claims and summary, plus member names and the IDs of unclaimed seats (the same names `GET /api/v1/join/{token}` shows), never anything about other expenses. Resetting a share link (`POST /api/v1/expenses/{id}/share-link` with `{ "reset": true }`) rotates `share_token` so the old link stops working for new visitors and revokes legacy `expense_only` grants for that expense, but does not remove anyone who already joined the group through it. Organizers can release an erroneously claimed seat via `POST /api/v1/groups/{id}/members/{memberId}/release`.
   - **Legacy `expense_only` guests:** Every `GroupMember` DTO exposes `access_scope` (`'group'` | `'expense_only'`). Guests who joined through a bill link before it granted group access keep `access_scope = 'expense_only'` plus `expense_share_grants(expense_id, member_id)` rows until they join again; they are never upgraded silently and no migration touches them. Calling `POST /api/v1/shared/{token}/join` again upgrades their seat in place (claims, splits and settlements kept); passing a different unclaimed `member_id` merges their seat into it exactly as an invite join does (`409 SEAT_MERGE_CONFLICT` on overlap). Until then, `expense_only` guests are excluded from `GET /api/v1/groups` and rejected with `403 FORBIDDEN` on all full-group routes, unrelated expenses, expense history, item CRUD, extra-charge edits, and `POST /api/v1/expenses/{id}/share-link`. Via `CanUserAccessExpense`, they may only read `GET /api/v1/expenses/{id}/itemized` and `GET /api/v1/receipts/{receiptId}` for the granted expense, and call `PUT /api/v1/expenses/{id}/items/{itemId}/claims` **strictly for single-member self-claims** (`member_id` omitted or equal to their own member ID with explicit `on: boolean`; batch `member_ids`, `{ all: true }`, or targeting another member returns `403 FORBIDDEN`).
   - Guests can also use `PUT /api/v1/expenses/{id}/claims` for the granted expense. Each operation can add or remove their own claims. An operation assigning everyone or naming any other member fails the whole batch with `403 FORBIDDEN`.
   - **Shared Preview & Itemized Guest Payout Minimization:** `GET /api/v1/shared/{token}`, `GET /api/v1/expenses/{id}/itemized`, and both claims PUT routes only expose `payment_method` / `payment_handle` for the **expense payer** when the viewer is an `expense_only` guest (non-payer members have their payout fields cleared; anonymous `/shared/{token}` previews clear all payout fields, omit `user_id` and `role`, and set `can_access_receipt: false`). `GET /api/v1/shared/{token}` also returns the viewer's own `viewer_payable_minor` and `viewer_net_minor` (omitted for non-members) so settled guests are not prompted to double-pay. Unknown or reset tokens return `404 NOT_FOUND`. Existing full group members keep `access_scope = 'group'`; when an `expense_only` guest opens a full group invite (`GET /api/v1/join/{token}`), the preview returns `already_member: false` with `existing_guest_member_id`, and `POST /api/v1/join/{token}` upgrades their guest seat in place to `access_scope = 'group'` (or merges it into a chosen unclaimed placeholder, rejecting overlapping expense/claim history with `409 SEAT_MERGE_CONFLICT`).
2. **Invite & Share Token Isolation & Log Redaction:**
   - `groupDTO` (`GET /groups`, `GET /groups/{id}`, `POST /groups`, `PATCH /groups/{id}`, `PUT /groups/{id}/archive`, `POST /join/{token}`, `POST /receipts/create-expense`) intentionally omits `invite_token` and derives caller-specific `status` (`"active"` \| `"archived"`) and `last_activity_at` (newest expense `created_at` including soft-deleted expenses, or group `created_at` if none).
   - **Personal archive privacy invariant:** Each member's `group_members.archived` preference is private to that member and **never appears in `GroupMember` / `groupMemberDTO` responses** (including group detail, member lists, invite previews, and itemized views).
   - `invite_token` is only returned by `GET /api/v1/groups/{id}/invites` and `POST /api/v1/groups/{id}/invites/rotate`, both gated by `manage:invites`.
   - **`share_token` non-exposure invariant:** General expense list/detail DTOs (`expenseResponse` on `GET /groups/{id}/expenses`, `GET /expenses/{id}`, `GET /expenses/{id}/itemized`, `GET /shared/{token}`) **never expose `share_token`** — they expose only boolean `has_share_token`. The raw `share_token` is returned only by `POST /api/v1/expenses/{id}/share-link` and optionally by `POST /api/v1/receipts/create-expense` when `create_share_token: true`, both for full group members. Because a share link lets people join the group, Bearer tokens need `manage:invites` in addition to `write:expenses` on both (sessions are unaffected). The scope is checked before any write and before an idempotent replay that would return a share token; a missing scope returns `403 INSUFFICIENT_SCOPE` with `details.required_scope = "manage:invites"`. A receipt request without `create_share_token` needs only `write:expenses`.
   - `redactLogPath()` in `router.go` canonicalizes paths (`path.Clean`, normalizing double slashes / traversal segments) before rewriting `/join/<token>`, `/api/v1/join/<token>`, `/claim/<token>`, `/api/v1/claim/<token>`, `/e/<token>`, `/api/v1/shared/<token>`, `/scan/<token>`, `/api/v1/scan-handoff/<token>`, and the link preview images `/og/e/<token>.png` and `/og/join/<token>.png` to `[redacted]` in both access logs and panic recovery logs.
   - **Link previews ([`internal/api/link_previews.go`](../internal/api/link_previews.go), [`internal/linkpreview/`](../internal/linkpreview/)):** `index.html` served for `/e/{token}` and `/claim/{token}` carries the bill's title, `Tap what you had and see your share`, and an image of the payer's first name and the title; `/join/{token}` carries `Join <group>` and an image of the group name. `/scan/{token}` and dead or unknown tokens get one generic card (`/og/link.png`), byte-identical whichever it was; the page itself is unchanged. Only these routes do a lookup: one indexed query on the read pool selecting just the title and payer name (`GetSharedBillLinkPreview`, which fails in the same cases `GET /api/v1/shared/{token}` returns `404`) or the group name (`GetInviteLinkPreviewGroupName`), after a base64url shape check and with a 2s timeout. Any failure falls back to the generic card. Titles and names are normalized to NFC before clipping. Tags are HTML-escaped and never contain amounts, other names, or the token outside the image and `og:url` URLs. Live links add `og:url`, the absolute share URL with no query (`/e/{token}` for both bill forms, `/join/{token}` for invites); the generic card has none, so it stays identical for dead and unknown tokens. `og:image:alt` says only what the image draws: if the font can draw none of the payer's name (for example `王小明`), both use the nameless wording (`Split the bill for <title>`). The image URL must carry the token, so: those pages and `/og/e/*`, `/og/join/*` images are `Cache-Control: private, no-store` (pages also drop `Last-Modified`, so no cache can revalidate a reset link's old title), images send `X-Robots-Tag: noindex, nofollow`, and `/og/` is in `secretSharePrefixes` so a stray `/og/...` path gets no analytics beacon. Images are re-looked-up on every request and cached only by the text drawn, so a reset link shows the generic image at once. Page lookups have their own per-IP budget (60/min, burst 60); past it the page still loads, with the generic card. Image requests are limited separately per IP (30/min, burst 30, `429 RATE_LIMITED`); at most 2 renders run at once (others wait up to 5s, then `503` + `Retry-After`) and finished PNGs sit in an 8 MiB LRU. Absolute URLs use `BASE_URL`, falling back to the request host exactly like `buildSharedExpenseURL`.
3. **Constant-Time Login, Password Limits & Self-Hosted Google OIDC (PKCE):**
   - Passwords require 6–72 bytes (`bcrypt.DefaultCost`).
   - `AuthenticateUser` performs a dummy bcrypt verification (`getDummyPasswordHash()`) both when an email is not found and when an SSO-only account has an empty `password_hash`, preventing timing side-channels and blocking password login on SSO-only accounts.
   - Google OAuth 2.0 + OIDC ([`internal/auth/google_oidc.go`](../internal/auth/google_oidc.go), [`internal/api/auth_oauth.go`](../internal/api/auth_oauth.go)) uses Auth Code + PKCE (`S256`), a short-lived (10m) HMAC-SHA256-signed `HttpOnly` `SameSite=Lax` cookie (`swf_oauth_state`, scoped to `/api/v1/auth/google`), strict same-origin `next` path validation (blocking open redirects, protocol-relative URLs, backslashes, and `/api/*`), and cryptographic RS256 JWKS verification (`iss`, `aud`/`azp`, `exp`, `iat`, `nonce`, `sub`, `email_verified == true`) with zero third-party SaaS fees or CSP weakening. Access logs log only `r.URL.Path` (never query strings like `?code=...&state=...` or `?next=/join/...`).
   - **Pre-Account Takeover Defense on First Google Link:** Older password accounts, and any created with codes off, were never verified (`users.email_verified_at` is `NULL`). Newer ones record `email_verified_at`, but the reset does not consult it yet and applies to every password account. `FindOrCreateOAuthUser` rejects conflicting Google subjects on an already-linked email (`ErrOAuthAccountConflict` → `?auth_error=google_account_conflict`), and on a first-time Google link to an existing password account it atomically clears `password_hash`, `payment_method`, `payment_handle`, deletes all active `sessions`, and revokes all active `api_tokens` (redirecting with `?linked=1` so the user is notified and can re-enter payout details).
   - **Email Signup Codes:** With codes on, no user or session exists until the 6-digit code is entered.
     - **A code is bound to its `verification_id`, never to the email.** Otherwise someone could start a signup with your address and their password, and the code you enter would open an account they can log in to.
     - A code lasts 10 minutes and allows 5 wrong tries. Resend cancels the old code, unless the new email fails to send. A pending signup lasts 1 hour, so resend stops after 50 minutes (`404`) to give every code its full 10, and expired ones are cleared when new signups arrive.
     - Codes are stored hashed and passwords as bcrypt. Codes, passwords and verification IDs are never logged.
     - The email contains no user-supplied text, not even the submitted name, so strangers cannot use us to send their own message. It is built in [`internal/email/signup_code.go`](../internal/email/signup_code.go). The subject includes the code. Its images are served from `BASE_URL` (`web/public/email/`), so they only load when that address is public.
     - Signup checks the fields, then Turnstile, then whether the email is taken. If Resend or Turnstile is down, signup fails; it never skips the check.
4. **Rate Limiting, Proxy-Safe IP Parsing & Scan Quotas:** Per-IP token bucket (`10,000` max buckets, `10m` TTL) returns `429 RATE_LIMITED` + `Retry-After` on `/api/v1/auth/{login,signup,register,signup/verify,signup/resend,google/start,google/callback}` (20/min, burst 30), `/api/v1/join/*`, `/api/v1/claim/*`, `/api/v1/shared/*`, `/api/v1/scan-handoff/*`, & `/api/v1/receipt-handoffs` (30/min, burst 40), `/api/v1/receipts`, `/api/v1/receipts/scan`, & `/api/v1/receipts/{receiptId}/extract` (15/min, burst 20), and all remaining `/api/v1/*` routes (120/min, burst 240). Link preview images (`/og/e/*`, `/og/join/*`) have their own limiter in the handler (30/min, burst 30), and so do the preview lookups on `/e/*`, `/claim/*` and `/join/*` pages (60/min, burst 60; past it the page gets the generic card instead of a `429`). `clientIPWithMode` (`TRUST_PROXY_HEADERS`: `auto`/`xff` picks the rightmost public IP in `X-Forwarded-For` to defeat left-side spoofing; `cloudflare` trusts `CF-Connecting-IP`; `none` uses `RemoteAddr`). `POST /api/v1/receipts/scan` and uncached `POST /api/v1/receipts/{receiptId}/extract` additionally enforce both a per-authenticated-user daily quota (`RECEIPT_USER_DAILY_LIMIT`, default 50) and a global daily circuit breaker (`RECEIPT_GLOBAL_DAILY_LIMIT`, default 500) (`429 RATE_LIMITED`), and sanitize upstream AI provider errors before returning `502 RECEIPT_SCAN_FAILED` so raw provider payloads/keys never leak to clients. Raw uploads (`POST /api/v1/receipts`) do not call AI or consume daily scan quotas and work even when AI scanning is unconfigured, while enforcing a per-user daily upload quota (200/day) and a 100-orphan per-user cap (`429 RATE_LIMITED`) plus lossless server-side EXIF/text metadata stripping (`receipt.StripImageMetadata`). Signup codes are also limited per address: 5 emails per hour (`429 EMAIL_LIMIT_REACHED`), with resend available 60 seconds after the last send (`429 RESEND_TOO_SOON`).
5. **Request Size, Image Validation & Strict JSON:** `DecodeJSON` enforces `MaxJSONBodyBytes = 1 MB` (`413 BODY_TOO_LARGE`) and rejects trailing JSON tokens (`400 INVALID_JSON`). Receipt uploads enforce `RECEIPT_MAX_UPLOAD_BYTES` (default 5 MiB) via `http.MaxBytesReader` and verify JPEG/PNG/WebP magic bytes (`400 INVALID_IMAGE`).
6. **Browser Security Headers:** Every response sets `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, and `Content-Security-Policy` (`default-src 'self'; script-src 'self' https://static.cloudflareinsights.com https://challenges.cloudflare.com; frame-src https://challenges.cloudflare.com; img-src 'self' data: blob:; connect-src 'self' https://cloudflareinsights.com; frame-ancestors 'none'; base-uri 'self'; object-src 'none'`; Google Fonts allowed for styles/fonts). The two exact Cloudflare analytics hosts (no wildcards or broad schemes) allow Cloudflare Web Analytics' cookieless beacon script (`https://static.cloudflareinsights.com`) and RUM reporting (`https://cloudflareinsights.com`) while keeping CSP strict. `https://challenges.cloudflare.com` is allowed in `script-src` and `frame-src` only, for the Turnstile signup check. When `CLOUDFLARE_WEB_ANALYTICS_TOKEN` is set (manual beacon mode, with Cloudflare automatic setup disabled), `NewSPAHandlerWithAnalytics` injects the beacon `<script>` into `index.html` only for non-secret routes and omits it on secret-token routes (`/join/*`, `/e/*`, `/claim/*`, `/scan/*`, matched case-insensitively) so invite, share, and handoff tokens are never sent to analytics. Turnstile is the accepted exception to keeping Cloudflare scripts off `/join/*` and `/e/*`: it could see those URLs, and loads there only when someone chooses to sign up by email. The SPA fallback also sets `X-Robots-Tag: noindex, nofollow` on `index.html` served for secret-token routes (`/join/*`, `/e/*`, `/claim/*`, `/scan/*`, and stray `/og/*` paths), overriding the page's `index, follow` meta tag. These prefixes are intentionally *not* disallowed in `robots.txt`: crawlers must be able to fetch the page to see `noindex`, otherwise a linked token URL can still be indexed as a bare URL.
7. **Payment Deep-Link & Handle Sanitization (`SettleModal.svelte`):**
   - `sanitizePaymentHandle` strips leading `@`/`$` and rejects URL schemes, whitespace, slashes, query/fragment/control chars (and restricts Cash App `$Cashtag` to `[A-Za-z0-9_-]+`).
   - Venmo (`venmo://paycharge?...`) and Cash App (`https://cash.app/$tag/...`) deep links **only include the numeric amount when `currency === "USD"`**; non-USD settlements omit the amount and show a conversion reminder.
8. **Outbound Historical FX Fetch Hardening (`internal/fx/`):**
   - **Zero SSRF:** Currency codes are strictly allowlisted against `domain.LookupCurrency` (153 active ISO 4217 codes) and dates are validated against strict `YYYY-MM-DD` (`>= 1999-01-01`, future dates clamped to UTC today) before building hardcoded HTTPS provider URLs.
   - **Bounded resources & no SQLite lock contention:** Outbound requests enforce `1.5s` per-attempt / `4s` per-fetch / `4.5s` overall batch timeouts, max 2 same-host redirects with HTTPS→HTTP downgrade rejection, `1 MiB` response body cap (`io.LimitReader`), bounded exponent parsing in `big.Rat`, singleflight deduplication + bounded failure cooldown, and execute strictly outside SQLite transactions. `FX_DISABLED=true` (and `APP_ENV=test`) disables outbound HTTP completely.

## `/api/v1` Endpoint Map

### Auth & API Tokens (`internal/api/auth_handlers.go`, `internal/api/auth_oauth.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `GET /api/v1/auth/providers` | Public | Returns `{google: bool, password: bool, email_verification: bool, turnstile_site_key?: string}` based on server config (`turnstile_site_key` omitted when unset; `Cache-Control: no-store`) |
| `GET /api/v1/auth/google/start` | Public (rate-limited) | Starts Google OAuth 2.0 + OIDC (PKCE `S256`) flow; preserves validated relative `?next=...` and optional supported `?currency=...` (default currency for a newly created account) in signed `swf_oauth_state` cookie (`302` or `503 OAUTH_NOT_CONFIGURED`) |
| `GET /api/v1/auth/google/callback` | Public (rate-limited) | Verifies state cookie + RS256 ID token (`iss`/`aud`/`nonce`/`email_verified`), links/creates user (resetting password/sessions/tokens/payout on first link to a password account), sets `swf_session` cookie, redirects to `next` (with `?welcome=1` for new accounts, `?linked=1` for first-time links, or `?auth_error=...` on cancel/conflict/failure) |
| `POST /api/v1/auth/signup` (alias `/register`) | Public (rate-limited) | Optional `default_currency`, else inferred from `Accept-Language` region, else `USD` (`400 UNSUPPORTED_CURRENCY` if invalid). **Codes on:** takes `turnstile_token` (required when Turnstile is configured; single-use, so reset the widget after every failed signup), saves a pending signup, emails a code and returns `{verification_id, email, expires_at, resend_at}` (`202`, RFC 3339 times; no user or session yet). **Codes off:** creates user, sets `swf_session` cookie, returns `{user, csrf_token}` (`201`). Errors: `400 BOT_CHECK_FAILED`, `403 PASSWORD_AUTH_DISABLED`, `409 EMAIL_TAKEN`, `429 EMAIL_LIMIT_REACHED`, `503 BOT_CHECK_UNAVAILABLE` / `EMAIL_SEND_FAILED` / `SIGNUP_UNAVAILABLE` |
| `POST /api/v1/auth/signup/verify` | Public (rate-limited) | `{verification_id, code}`; creates user, deletes the pending signup, sets `swf_session` cookie, returns `{user, csrf_token}` (`201`; `400 INVALID_CODE`, `404 VERIFICATION_NOT_FOUND`, `409 EMAIL_TAKEN` if taken since signup, `410 CODE_EXPIRED`) |
| `POST /api/v1/auth/signup/resend` | Public (rate-limited) | `{verification_id}`; emails a new code, cancels the old one and returns the same shape as signup (`202`; `404 VERIFICATION_NOT_FOUND`, `429 RESEND_TOO_SOON` / `EMAIL_LIMIT_REACHED`, `503 EMAIL_SEND_FAILED`) |
| `POST /api/v1/auth/login` | Public (rate-limited) | Constant-time bcrypt login, sets cookie, returns `{user, csrf_token}` (`200`; `403 PASSWORD_AUTH_DISABLED` if disabled) |
| `POST /api/v1/auth/logout` | Any auth | Deletes session row and clears cookie |
| `GET /api/v1/auth/me` | Any auth | Returns `{user, csrf_token?}` |
| `PATCH /api/v1/auth/me` | **Session only** | Updates `name`, `payment_method`, `payment_handle`, `default_currency` (`400 UNSUPPORTED_CURRENCY` if invalid) |
| `GET /api/v1/tokens` | **Session only** | Lists user's tokens (metadata + `token_prefix` only) |
| `POST /api/v1/tokens` | **Session only** | Creates scoped `swf_...` token; returns one-time `plaintext` (`201`) |
| `DELETE /api/v1/tokens/{id}` | **Session only** | Revokes token (`revoked_at`) |

### Groups & Members (`internal/api/groups.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `GET /api/v1/groups` | `read:groups` | Lists all of the caller's groups in `created_at DESC, id DESC` order (includes `status`, `last_activity_at`, `members` & `total_spend_by_currency`; no `invite_token`) |
| `POST /api/v1/groups` | `manage:groups` + Idem | Creates group (with optional validated `emoji`) + owner + optional `initial_members` placeholders; returns full `Group` DTO with `status` and `last_activity_at` (`201`) |
| `GET /api/v1/groups/{id}` | `read:groups` | Group detail DTO with caller's `status` and `last_activity_at` (full member check) |
| `GET /api/v1/groups/{id}/snapshot` | `read:groups` **and** `read:balances` | Full members receive `{group, members, expenses, balances, settlements}` with the same field shapes and ordering as the corresponding individual endpoints |
| `PATCH /api/v1/groups/{id}` | `manage:groups` | Updates name, `emoji` (validated via `domain.ValidateGroupEmoji`; `""` resets to auto-inferred), currencies, `default_split_type`; returns `Group` DTO |
| `PUT /api/v1/groups/{id}/archive` | `manage:groups` | Sets caller's personal archive preference (`{"archived": true\|false}`) for any full group member (never affects other members; rejects missing/null `archived` with `400 VALIDATION_ERROR`); returns updated `Group` DTO (`200`) |
| `DELETE /api/v1/groups/{id}` | `manage:groups` (owner) | Deletes group (`204`) |
| `GET /api/v1/groups/{id}/members` | `read:groups` | Lists members (`access_scope`: `'group'` \| `'expense_only'`) with joined user payout info (never includes `archived`) |
| `POST /api/v1/groups/{id}/members` | `manage:groups` + Idem | Adds unclaimed placeholder member (optional `backfill_historical` / `add_to_historical_equal_expenses`; returns member fields + `backfilled_expense_count`) (`201`) |
| `PATCH /api/v1/groups/{id}/members/{memberId}` | `manage:groups` | Updates `display_name`; `role` change requires owner (blocks demoting last owner) |
| `POST /api/v1/groups/{id}/members/{memberId}/release` | `manage:groups` (owner) | Releases a claimed non-owner member seat back to an unclaimed placeholder (`user_id = NULL`, `claimed_at = NULL`, `archived = NULL`) while preserving historical ledger rows |
| `DELETE /api/v1/groups/{id}/members/{memberId}` | `manage:groups` | Removes member (blocks if member has activity or is last owner) (`204`) |

The snapshot checks full group membership and reads the group, members, active expenses, and non-voided settlements in one short SQLite read transaction. Group spend comes from the loaded expenses. The transaction closes before balance calculations, external historical FX lookups, and JSON encoding.

The snapshot returns all active expenses, unfiltered and unpaginated, matching `GET /api/v1/groups/{id}/expenses` without query parameters.

Bearer tokens need both read scopes. A missing scope returns `403 INSUFFICIENT_SCOPE` with the first missing required scope in `details.required_scope`. Sessions pass the scope check. Missing or invalid credentials return `401 UNAUTHORIZED`, non-members and `expense_only` guests receive `403 FORBIDDEN`, and a missing group returns `404 NOT_FOUND`.

The response omits invite and share tokens and exposes share-link presence through `has_share_token`. The caller's archive state appears only as `group.status`. Member objects omit `archived`.

### Invites & Join (`internal/api/invites.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `GET /api/v1/groups/{id}/invites` | `manage:invites` | Returns `{group_id, invite_token, invite_url, backfill_eligible_expense_count}` |
| `POST /api/v1/groups/{id}/invites/rotate` | `manage:invites` + Idem | Rotates 128-bit invite token, invalidating prior link (returns `backfill_eligible_expense_count`) |
| `GET /api/v1/join/{token}` | Public (rate-limited) | Preview: group name, `emoji`, currencies, `unclaimed_members`, `backfill_eligible_count`, `already_member` (`false` for `expense_only` guests), `existing_guest_member_id` |
| `POST /api/v1/join/{token}` | **Session only** (rate-limited) | Claim `claim_member_id`, upgrade `existing_guest_member_id` (`expense_only` → `group`, or merge with an unclaimed seat, `409 SEAT_MERGE_CONFLICT` on overlap), OR join as new member (with optional `add_to_historical_equal_expenses` & payout info) |

### Expenses & Bulk Operations (`internal/api/expenses.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `GET /api/v1/groups/{id}/expenses` | `read:groups` | Filters on `member_id`, `paid_by_member_id`/`paid_by`, `currency`, `from`/`to`, `q`, `limit`, and `offset`. For itemized expenses, `unclaimed_item_count` counts each line with any unclaimed units once, including zero-cost lines. It is omitted when zero. |
| `POST /api/v1/groups/{id}/expenses` | `write:expenses` + Idem | Creates expense + computed splits; attaches optional unattached `receipt_id` atomically for **all split types** (`equal`, `exact`, `percentage`, `itemized`) and emits `receipt_id` on all authenticated expense DTOs (`201`) |
| `PUT /api/v1/expenses/{id}/receipt` | `write:expenses` | Full group members only (re-checked inside the write tx); attaches or replaces an expense's receipt photo (`{"receipt_id", "expected_receipt_id?"}`) in one transaction, returning `409 RECEIPT_CONFLICT` if `expected_receipt_id` mismatches, bumps `updated_at`, records an `updated` audit event (`{"receipt": "added" | "replaced"}`), and returns updated `expenseResponse` (`200`) without altering splits or balances |
| `DELETE /api/v1/expenses/{id}/receipt` | `write:expenses` | Full group members only (re-checked inside the write tx); deletes an expense's attached receipt photo in one transaction (optional `?expected_receipt_id=` query guard returning `409 RECEIPT_CONFLICT` on mismatch), bumps `updated_at`, records `{"receipt": "removed"}` when a receipt existed, and returns updated `expenseResponse` (`200`) without altering splits or balances |
| `PATCH /api/v1/groups/{id}/expenses/bulk` | `write:expenses` | Atomic bulk update of currency, payer, or equal split reset (blocks converting itemized expenses with `409`; `409 CURRENCY_PRECISION_MISMATCH` when a kept amount would change decimal places). A change that leaves an expense's paid and settle currencies different is `400 VALIDATION_ERROR` with `expense_id`, because bulk carries no amount or rate; nothing in the batch is saved |
| `DELETE /api/v1/groups/{id}/expenses/bulk` | `write:expenses` | Atomic bulk soft-delete; payments made for the expenses stay in the ledger |
| `GET /api/v1/groups/{id}/expenses/{expenseId}/history` | `read:groups` | Single-tx read-only snapshot (`GetExpenseHistoryPage`) ordered `seq DESC` (full group members only); supports `before_seq` cursor pagination (`has_more`, `next_before_seq`) alongside `limit` (1–200, default 50) & `offset` (default 0); includes soft-deleted expenses; resolves actor with group-alias precedence (`gm.display_name` → `actor_name_snapshot` → `u.name` → `'Unknown'`) + `auth_method` (`session`/`bearer`). Bearer tokens with `read:groups` but without `read:balances` have `note`, `payment_method`, and `settlement_total_minor` redacted from `split_settled`/`settlement_voided` payloads. |
| `GET /api/v1/expenses/{id}` | `read:groups` | Single active expense with splits, each with derived `paid_minor` (never exposes `share_token`) |
| `PATCH /api/v1/expenses/{id}` | `write:expenses` | Atomic read-modify-write via `PatchExpense`. Converting to or from itemized is `400`. See [currency edits](financial-model.md#currency-edits) for when `settle_amount_minor` or `fx_rate_micros` is required |
| `DELETE /api/v1/expenses/{id}` | `write:expenses` | Soft-deletes expense; payments made for it stay in the ledger (`204`) |
| `POST /api/v1/expenses/{id}/restore` | `write:expenses` | Restores soft-deleted expense |

### Receipt Photos, On-Demand AI Scanning, Phone Handoff Mailbox & Receipt-First (`internal/api/receipts.go`, `internal/api/handoff.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `POST /api/v1/receipts` | `write:expenses` (IP + 200/day per-user + 100-pending cap) | Raw photo-only multipart `image` upload (zero AI call, no AI scan quota, works when AI is unconfigured); validates magic bytes & 5 MiB cap via `ValidateImage`, losslessly strips EXIF/GPS/text metadata via `StripImageMetadata`, stores unattached receipt (`expense_id = NULL`, purged after 24h if unattached), and returns `{receipt_id, image_url}` (`201`) |
| `POST /api/v1/receipts/{receiptId}/extract` | `write:expenses` (IP + per-user rate-limited, serialized per receipt) | On-demand AI extraction for an already-uploaded receipt; accepts optional JSON `{"group_id", "currency"}`. Unattached receipts require the original uploader (`403` otherwise); attached receipts require full group membership. Concurrent calls on the same receipt are serialized so AI/quota is charged at most once. Re-reconciles cached `raw_extraction` against the current fallback currency (`200`) without calling AI or charging scan quotas when already extracted; otherwise charges scan quotas, runs AI extraction, persists `extraction_json`, and returns `scanReceiptResponse` (`200`) |
| `POST /api/v1/receipts/scan` | `write:expenses` (IP + per-user rate-limited) | Multipart `image` (+ optional `group_id`, `currency`); runs AI extraction + deterministic reconciliation (with sanitized provider errors); stores receipt BLOB and returns `{receipt_id, image_url, provider, extraction, discrepancies}` (`200`). `extraction.detected_currency` is populated only when a supported currency was explicitly printed on the receipt and omitted when falling back (e.g., ambiguous bare `$`) |
| `GET /api/v1/receipts/{receiptId}` (alias `/image`) | `read:groups` | Streams stored receipt image (`Cache-Control: private, no-store`); attached receipts require `CanUserAccessExpense` (full group members or `expense_share_grants` grantees; blocks removed members and soft-deleted expenses even for the uploader), unattached receipts require `uploaded_by == user.ID` |
| `POST /api/v1/receipts/create-expense` | `write:expenses` (+ `manage:groups` when creating a new group, + `manage:invites` with `create_share_token: true`) + Idem | Atomic Receipt-First or Group-First creation: attaches receipt, creates live itemized expense (auto-creating a new group + placeholders requires `manage:groups` scope; optional `create_share_token: true`) (`201`) |
| `POST /api/v1/receipt-handoffs` | **Session only** (rate-limited) | Creates an ephemeral 10-minute phone-camera mailbox (`hnd_...`) with a 192-bit single-use token stored only as SHA-256 hash and an active expiry timer that wipes RAM even on idle servers; returns `{id, handoff_path, handoff_url, status, expires_at, ttl_seconds}` (`201`, `Cache-Control: no-store`, max 5 active per user / 200 global) |
| `GET /api/v1/receipt-handoffs/{id}` | **Session only** | Owner-only status poll (`waiting` \| `connected` \| `uploaded` \| `expired`, never exposes secret token) |
| `GET /api/v1/receipt-handoffs/{id}/image` | **Session only** | Owner-only download of the temporary uploaded receipt photo (`Cache-Control: no-store`); desktop immediately calls `DELETE` and feeds the `File` into `POST /api/v1/receipts/scan` (`404 HANDOFF_NO_IMAGE`, `410 HANDOFF_EXPIRED`) |
| `DELETE /api/v1/receipt-handoffs/{id}` | **Session only** | Owner-only immediate revocation & RAM wipe (`204`) |
| `GET /api/v1/scan-handoff/{token}` | Public (rate-limited) | Unauthenticated phone status check (zero PII); transitions `waiting` → `connected` (`404 HANDOFF_NOT_FOUND`, `410 HANDOFF_EXPIRED`) |
| `POST /api/v1/scan-handoff/{token}/upload` | Public (rate-limited) | Unauthenticated single-use multipart `image` upload validated before reading body and checked via `receipt.ValidateImage` (JPEG/PNG/WebP magic bytes, dimensions, 5 MiB cap; invalid image does not consume token) (`200`; `400 INVALID_IMAGE`, `409 HANDOFF_ALREADY_USED`, `410 HANDOFF_EXPIRED`, `413 BODY_TOO_LARGE`) |

### Live Itemized Expenses, Line Items & Unit Claims (`internal/api/itemized.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `POST /api/v1/groups/{id}/expenses/itemized` | `write:expenses` + Idem | Creates a live itemized expense with items, optional initial claims, extra charges, optional FX override, and optional `receipt_id` (`201`) |
| `GET /api/v1/expenses/{id}/itemized` | `read:groups` | Returns live itemized detail (`expense`, `items`, `members`, `summary`, `has_receipt`, `receipt_id`, `viewer_member_id`, `can_assign_others`); accessible to full group members and `expense_only` grant holders |
| `PATCH /api/v1/expenses/{id}/itemized` | `write:expenses` | Full group members only; updates `title`, `expense_date`, `paid_by_member_id`, `tax_minor`, `tip_minor`, `fee_minor`, `discount_minor`, `receipt_id`, and/or replaces `items`, recompiling splits in place |
| `POST /api/v1/expenses/{id}/items` | `write:expenses` + Idem | Full group members only. Adds a line item and recompiles live splits (`201`). Omit `position` to append. Supply it to use the same ordering as the item PATCH route. |
| `PATCH /api/v1/expenses/{id}/items/{itemId}` | `write:expenses` | Full group members only; updates `description`, `quantity` (pruning claims with `unit_index > quantity`), `unit_price_minor`/`clear_unit_price`, `amount_minor`, or `position` and recompiles live splits |
| `DELETE /api/v1/expenses/{id}/items/{itemId}` | `write:expenses` | Full group members only; deletes line item & claims and recompiles live splits (rejects if 0 items remain) |
| `PUT /api/v1/expenses/{id}/items/{itemId}/claims` | `write:expenses` | Updates claims on all units (`unit_index` omitted/`null`) or one unit (`unit_index: 1..quantity`) and recompiles live splits. Full group members can toggle a member (`member_id`, optional `on`), assign everyone atomically server-side (`{ all: true }`, resolved inside the write tx), or batch-replace (`member_ids`); `expense_only` guests are strictly scoped to toggling their own `member_id` with explicit `on: boolean` |
| `PUT /api/v1/expenses/{id}/claims` | `write:expenses` + Idem | Applies `{ items: [{ item_id, unit_index?, member_id?, on?, member_ids?, all? }] }` in order within one transaction. An omitted or null unit index targets every unit. Returns updated itemized detail (`200`). |

Each operation uses one mode. Send `member_id` with an explicit `on` value to set or remove an individual's claim while preserving other claims. Full group members can also replace all target claims with `member_ids` or assign all active eligible members with `all: true`. For a guest, `member_ids: [their_member_id]` sets their claim and `member_ids: []` removes it, with both preserving other claims.

A batch that changes claims adds one `updated` history event. `changes.item_claims` lists each changed item's `item_id`, `description`, and `before` and `after` maps from unit indices to claimant IDs. Unclaimed units are absent from those maps.

### Durable Share Links & Shared Expense View (`internal/api/claim_links.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `POST /api/v1/expenses/{id}/share-link` | `write:expenses` + `manage:invites` + Idem | Full group members only; lazily creates/returns durable 256-bit `share_token`, `share_path` (`/e/{token}`), and `share_url`. Optional `{ "reset": true }` rotates the token, invalidates the previous link, and revokes legacy `expense_only` grants for that expense; people who already joined the group through the link stay members (`200`) |
| `GET /api/v1/shared/{token}` | Public / optional auth (rate-limited) | Shared expense preview (`group_id`, `group_name`, `authenticated`, `is_group_member`, `viewer_member_id`, `can_assign_others`, `claimable_member_ids`, `viewer_payable_minor`, `viewer_net_minor`, `can_access_receipt`, `expense`, `items`, `members`, `summary`, `has_receipt`, `receipt_id`); exposes payout handles for the payer only once authorized and omits `user_id`/`role` when anonymous (`404` if invalid/reset) |
| `POST /api/v1/shared/{token}/join` | **Session only** (rate-limited) | Joins the group with `access_scope = 'group'`, as an invite does: claims any unclaimed seat (`member_id` in `claimable_member_ids`, `409 SEAT_ALREADY_CLAIMED` if taken) or adds a new seat (`display_name`, default the account name). Full group members are unchanged. A legacy `expense_only` guest is upgraded in place (an omitted `display_name` keeps their seat name) or merged into the picked seat (`409 SEAT_MERGE_CONFLICT`). Returns the shared expense view with `is_group_member: true` |

### Settlements (`internal/api/settlements.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `GET /api/v1/groups/{id}/settlements` | `read:balances` | Lists settlements, with `expense_id` when the payment was for one expense (`?include_voided=true` optional) |
| `POST /api/v1/groups/{id}/settlements` | `write:settlements` + Idem | Records a payment (`201`). With `expense_id`: `from_member_id` is enough; recipient and currency come from the expense and `amount_minor` defaults to the share not yet paid toward it. Without: `to_member_id`, `currency`, and `amount_minor` are required. See [limits](financial-model.md#payments) |
| `POST /api/v1/settlements/{id}/void` (alias `DELETE /api/v1/settlements/{id}`) | `write:settlements` | Undoes a payment; balances and `paid_minor` stop counting it |

### Balances, Cross-Group Search, Digest & Meta (`internal/api/balances.go`, `openapi.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `GET /api/v1/groups/{id}/balances` | `read:balances` | Per-currency `member_balances` and suggested `transfers`, plus `unified_summary` (default-currency historical FX converted per-member nets, `owes`/`owed_by`, and `fx_status`) |
| `GET /api/v1/balances/search` | `read:balances` | Cross-group search of suggested transfers (`member`, `group_id`, `group`, `currency`). Someone who is square overall does not appear |
| `GET /api/v1/groups/{id}/digest` | `read:balances` | Compact agent summary: balances, outstanding transfers, recent expenses/settlements, unclaimed seats |
| `GET /api/v1/openapi.json` | Public | Cached OpenAPI 3.1.0 specification |
| `GET /healthz` | Public | DB ping readiness probe (`200` / `503`) |

## Canonical Error Envelope & Codes

All API errors return `{"error": {"code": "...", "message": "...", "details": {...}}}` ([`internal/api/errors.go`](../internal/api/errors.go)):

| HTTP | Codes |
| :--- | :--- |
| `400` | `INVALID_JSON`, `VALIDATION_ERROR`, `INVALID_AMOUNT`, `INVALID_IMAGE`, `UNSUPPORTED_CURRENCY`, `CURRENCY_NOT_ALLOWED`, `NO_PARTICIPANTS`, `DUPLICATE_PARTICIPANT`, `INVALID_PARTICIPANT`, `INVALID_SPLIT_TYPE`, `NOT_ITEMIZED_EXPENSE`, `NO_ITEMS`, `INVALID_ITEM`, `INVALID_QUANTITY`, `INVALID_UNIT_INDEX`, `INVALID_DISCOUNT`, `SPLIT_SUM_MISMATCH`, `PERCENTAGE_SUM_MISMATCH`, `BOT_CHECK_FAILED` (Turnstile token missing, invalid, expired or reused), `INVALID_CODE` (includes `details.attempts_remaining`) |
| `401` | `UNAUTHORIZED`, `INVALID_CREDENTIALS` |
| `403` | `FORBIDDEN`, `CSRF_INVALID`, `INSUFFICIENT_SCOPE`, `SESSION_REQUIRED`, `PASSWORD_AUTH_DISABLED` |
| `404` | `NOT_FOUND`, `INVITE_NOT_FOUND`, `ITEM_NOT_FOUND`, `RECEIPT_NOT_FOUND`, `HANDOFF_NOT_FOUND`, `HANDOFF_NO_IMAGE`, `VERIFICATION_NOT_FOUND` (unknown, finished or over 1 hour old, or 50 minutes for resend; start again) |
| `409` | `EMAIL_TAKEN`, `IDEMPOTENCY_CONFLICT`, `MEMBER_HAS_ACTIVITY`, `CANNOT_REMOVE_LAST_OWNER`, `ALREADY_MEMBER`, `SEAT_ALREADY_CLAIMED`, `SEAT_MERGE_CONFLICT`, `RECEIPT_ALREADY_ATTACHED`, `CANNOT_BULK_CONVERT_ITEMIZED`, `ALREADY_SETTLED`, `OVERPAYMENT`, `ALREADY_VOIDED`, `HANDOFF_ALREADY_USED` |
| `410` | `HANDOFF_EXPIRED`, `CODE_EXPIRED` (past 10 minutes or 5 wrong tries; resend still works) |
| `413` | `BODY_TOO_LARGE` |
| `429` | `RATE_LIMITED` (includes `Retry-After` header), `EMAIL_LIMIT_REACHED` and `RESEND_TOO_SOON` (both include `Retry-After` and `details.retry_after_seconds`) |
| `500` | `INTERNAL_ERROR` |
| `502` | `RECEIPT_SCAN_FAILED` |
| `503` | `RECEIPT_SCAN_UNAVAILABLE`, `OAUTH_NOT_CONFIGURED`, `HANDOFF_BUSY`, `BOT_CHECK_UNAVAILABLE` (Turnstile unreachable or rejects our secret), `EMAIL_SEND_FAILED` (can retry immediately), `SIGNUP_UNAVAILABLE` (email signup only partly configured) |

## Manual Account Deletion Runbook (v0.1)

Until a self-service `DELETE /api/v1/auth/me` endpoint is added, operator-fulfilled account deletion requests (promised within 30 days in `/privacy#your-choices`) follow this SQLite runbook:

1. Verify the request came from the account's registered email address.
2. Delete any group where the user is the sole claimed member (via `DELETE /api/v1/groups/{id}` or equivalent cascade).
3. Take a backup of the SQLite file, then run inside a transaction (`:uid` = target `users.id`):

```sql
PRAGMA foreign_keys = ON;
BEGIN;
DELETE FROM sessions         WHERE user_id = :uid;
DELETE FROM api_tokens       WHERE user_id = :uid;
DELETE FROM user_identities  WHERE user_id = :uid;
DELETE FROM idempotency_keys WHERE user_id = :uid;
DELETE FROM expense_receipts WHERE uploaded_by = :uid;
DELETE FROM pending_signups     WHERE email = (SELECT email FROM users WHERE id = :uid);
DELETE FROM signup_email_sends  WHERE email = (SELECT email FROM users WHERE id = :uid);
UPDATE group_members SET display_name = 'Deleted member' WHERE user_id = :uid;
UPDATE users
   SET name = 'Deleted user',
       email = 'deleted+' || id || '@invalid',
       password_hash = '',
       payment_method = '',
       payment_handle = ''
 WHERE id = :uid;
COMMIT;
```

Keep `group_members.user_id` populated so the deleted user's seat does not revert into a claimable placeholder for anyone holding the group's invite link. Delete the temporary backup after verification and confirm completion to the user.
