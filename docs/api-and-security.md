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
- `POST /api/v1/claim/{token}/identify`, `POST /api/v1/claim/{token}/allocations`, `PATCH/DELETE /api/v1/claim/{token}/allocations/{allocationId}`, and `POST /api/v1/claim/{token}/finalize` (collaborative share-link mutations)

### Idempotency (`internal/api/idempotency.go`)
`WithIdempotency` wraps key `POST` creation/action routes (`POST /groups`, `POST /groups/{id}/members`, `POST /groups/{id}/invites/rotate`, `POST /groups/{id}/expenses`, `POST /groups/{id}/settlements`, `POST /receipts/create-expense`, `POST /expenses/{id}/items`, `POST /expenses/{id}/finalize`, `POST /expenses/{id}/share-links`):
- Triggered when `Idempotency-Key` header is present (max 256 chars).
- Keyed by `(key, user_id)` in `idempotency_keys`; stores `(method, path, response_code, response_body)` for all `< 500` responses.
- Reusing a key on a different method/path returns `409 IDEMPOTENCY_CONFLICT`.
- Replays return the cached status/body with header `X-Idempotent-Replay: true`.
- **Membership check runs BEFORE cache lookup:** For `/api/v1/groups/{id}/*`, `WithIdempotency` verifies active full group membership (`access_scope = 'group'`) before reading `idempotency_keys`. For `/api/v1/expenses/{id}/*`, it loads the active expense (`404 NOT_FOUND` if missing) and verifies full group membership in `exp.GroupID` before reading `idempotency_keys`, preventing removed members or `expense_only` guests from replaying cached responses.

## Security Hardening Checklist

Verified by [`internal/api/security_hardening_test.go`](../internal/api/security_hardening_test.go), [`internal/api/integrity_hardening_test.go`](../internal/api/integrity_hardening_test.go), and [`internal/api/itemized_test.go`](../internal/api/itemized_test.go):

1. **IDOR Prevention & `expense_only` Scope Isolation:**
   - Every group, member, expense, itemization, settlement, balance, and digest endpoint verifies the caller is a current **full group member** (`group_members.access_scope = 'group'`; `403 FORBIDDEN` if non-member or `expense_only`, `404 NOT_FOUND` if nonexistent). Group deletion and role changes additionally require `role == 'owner'`.
   - **Scoped Share Links (`expense_share_links` & `expense_share_grants`):** Guests identifying via `POST /api/v1/claim/{token}/identify` (either claiming an unclaimed placeholder seat or creating a new seat) receive `access_scope = 'expense_only'` plus an `expense_share_grants` row binding them to that single expense. They are excluded from `GET /api/v1/groups` and rejected with `403 FORBIDDEN` on all full-group and unrelated-expense routes; they may only interact with the granted expense via `/api/v1/claim/{token}/*` and view its receipt image. Existing full group members keep `access_scope = 'group'`, and joining later via a full group invite upgrades `expense_only` → `group` cleanly.
   - Expired or revoked share links fail closed with `410 SHARE_LINK_EXPIRED` / `410 SHARE_LINK_REVOKED` (unknown tokens return `404 SHARE_LINK_NOT_FOUND`).
2. **Invite & Share-Link Token Isolation & Log Redaction:**
   - `groupDTO` (`GET /groups`, `GET /groups/{id}`) intentionally omits `invite_token`.
   - `invite_token` is only returned by `GET /api/v1/groups/{id}/invites` and `POST /api/v1/groups/{id}/invites/rotate`, both gated by `manage:invites`.
   - Share link tokens are only returned by `/api/v1/expenses/{id}/share-links` (gated by full group membership and `write:expenses` / `manage:invites`).
   - `redactLogPath()` in `router.go` rewrites `/join/<token>`, `/api/v1/join/<token>`, `/claim/<token>`, and `/api/v1/claim/<token>` to `[redacted]` in both access logs and panic recovery logs.
3. **Constant-Time Login & Password Limits:**
   - Passwords require 6–72 bytes (`bcrypt.DefaultCost`).
   - `AuthenticateUser` performs a dummy bcrypt verification (`getDummyPasswordHash()`) when an email is not found so unknown emails do not return faster than wrong passwords.
4. **Rate Limiting:** Per-IP token bucket (`10,000` max buckets, `10m` TTL) returns `429 RATE_LIMITED` + `Retry-After` on `/api/v1/auth/{login,signup,register}` (20/min, burst 30), `/api/v1/join/*` & `/api/v1/claim/*` (30/min, burst 40), and `/api/v1/receipts/scan` (15/min, burst 20).
5. **Request Size, Image Validation & Strict JSON:** `DecodeJSON` enforces `MaxJSONBodyBytes = 1 MB` (`413 BODY_TOO_LARGE`) and rejects trailing JSON tokens (`400 INVALID_JSON`). Receipt uploads enforce `RECEIPT_MAX_UPLOAD_BYTES` (default 5 MiB) via `http.MaxBytesReader` and verify JPEG/PNG/WebP magic bytes (`400 INVALID_IMAGE`).
6. **Browser Security Headers:** Every response sets `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, and `Content-Security-Policy` (`default-src 'self'; script-src 'self'; img-src 'self' data: blob:; frame-ancestors 'none'; object-src 'none'`; Google Fonts allowed for styles/fonts).
7. **Payment Deep-Link & Handle Sanitization (`SettleModal.svelte`):**
   - `sanitizePaymentHandle` strips leading `@`/`$` and rejects URL schemes, whitespace, slashes, query/fragment/control chars (and restricts Cash App `$Cashtag` to `[A-Za-z0-9_-]+`).
   - Venmo (`venmo://paycharge?...`) and Cash App (`https://cash.app/$tag/...`) deep links **only include the numeric amount when `currency === "USD"`**; non-USD settlements omit the amount and show a conversion reminder.
8. **Outbound Historical FX Fetch Hardening (`internal/fx/`):**
   - **Zero SSRF:** Currency codes are strictly allowlisted against `domain.LookupCurrency` (15 ISO codes) and dates are validated against strict `YYYY-MM-DD` (`>= 1999-01-01`, future dates clamped to UTC today) before building hardcoded HTTPS provider URLs.
   - **Bounded resources & no SQLite lock contention:** Outbound requests enforce `1.5s` per-attempt / `4s` per-fetch / `4.5s` overall batch timeouts, max 2 same-host redirects with HTTPS→HTTP downgrade rejection, `1 MiB` response body cap (`io.LimitReader`), bounded exponent parsing in `big.Rat`, singleflight deduplication + bounded failure cooldown, and execute strictly outside SQLite transactions. `FX_DISABLED=true` (and `APP_ENV=test`) disables outbound HTTP completely.

## `/api/v1` Endpoint Map

### Auth & API Tokens (`internal/api/auth_handlers.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `POST /api/v1/auth/signup` (alias `/register`) | Public (rate-limited) | Creates user, sets `swf_session` cookie, returns `{user, csrf_token}` (`201`) |
| `POST /api/v1/auth/login` | Public (rate-limited) | Constant-time bcrypt login, sets cookie, returns `{user, csrf_token}` (`200`) |
| `POST /api/v1/auth/logout` | Any auth | Deletes session row and clears cookie |
| `GET /api/v1/auth/me` | Any auth | Returns `{user, csrf_token?}` |
| `PATCH /api/v1/auth/me` | **Session only** | Updates `name`, `payment_method`, `payment_handle` |
| `GET /api/v1/tokens` | **Session only** | Lists user's tokens (metadata + `token_prefix` only) |
| `POST /api/v1/tokens` | **Session only** | Creates scoped `swf_...` token; returns one-time `plaintext` (`201`) |
| `DELETE /api/v1/tokens/{id}` | **Session only** | Revokes token (`revoked_at`) |

### Groups & Members (`internal/api/groups.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `GET /api/v1/groups` | `read:groups` | Lists caller's groups (includes `members` & `total_spend_by_currency`; no `invite_token`) |
| `POST /api/v1/groups` | `manage:groups` + Idem | Creates group + owner + optional `initial_members` placeholders (`201`) |
| `GET /api/v1/groups/{id}` | `read:groups` | Group detail DTO (member check) |
| `PATCH /api/v1/groups/{id}` | `manage:groups` | Updates name, currencies, `default_split_type`, `simplify_debts` |
| `DELETE /api/v1/groups/{id}` | `manage:groups` (owner) | Deletes group (`204`) |
| `GET /api/v1/groups/{id}/members` | `read:groups` | Lists members with joined user payout info |
| `POST /api/v1/groups/{id}/members` | `manage:groups` + Idem | Adds unclaimed placeholder member (optional `backfill_historical` / `add_to_historical_equal_expenses`; returns member fields + `backfilled_expense_count`) (`201`) |
| `PATCH /api/v1/groups/{id}/members/{memberId}` | `manage:groups` | Updates `display_name`; `role` change requires owner (blocks demoting last owner) |
| `DELETE /api/v1/groups/{id}/members/{memberId}` | `manage:groups` | Removes member (blocks if member has activity or is last owner) (`204`) |

### Invites & Join (`internal/api/invites.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `GET /api/v1/groups/{id}/invites` | `manage:invites` | Returns `{group_id, invite_token, invite_url, backfill_eligible_expense_count}` |
| `POST /api/v1/groups/{id}/invites/rotate` | `manage:invites` + Idem | Rotates 128-bit invite token, invalidating prior link (returns `backfill_eligible_expense_count`) |
| `GET /api/v1/join/{token}` | Public (rate-limited) | Preview: group name, currencies, `unclaimed_members`, `backfill_eligible_count`, `already_member` |
| `POST /api/v1/join/{token}` | **Session only** (rate-limited) | Claim `claim_member_id` OR join as new member (with optional `add_to_historical_equal_expenses` & payout info) |

### Expenses & Bulk Operations (`internal/api/expenses.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `GET /api/v1/groups/{id}/expenses` | `read:groups` | Filters: `member_id`, `paid_by_member_id`/`paid_by`, `currency`, `status`/`settled` (`all`/`settled`/`unsettled`/`pending`), `from`/`to`, `q`, `limit`, `offset` |
| `POST /api/v1/groups/{id}/expenses` | `write:expenses` + Idem | Creates expense + computed splits (supports `split_type: 'itemized'` with `items`, extra charges, `receipt_id`, `finalize`) (`201`) |
| `PATCH /api/v1/groups/{id}/expenses/bulk` | `write:expenses` | Atomic bulk update of currency, payer, or equal split reset (blocks converting itemized expenses) |
| `DELETE /api/v1/groups/{id}/expenses/bulk` | `write:expenses` | Atomic bulk soft-delete (rejects if any has active settlements) |
| `GET /api/v1/expenses/{id}` | `read:groups` | Single active expense with splits |
| `PATCH /api/v1/expenses/{id}` | `write:expenses` | Atomic read-modify-write via `PatchExpense`; preserves `settled_minor` |
| `DELETE /api/v1/expenses/{id}` | `write:expenses` | Soft-deletes expense (rejects if active settlements exist) (`204`) |
| `POST /api/v1/expenses/{id}/restore` | `write:expenses` | Restores soft-deleted expense |

### Receipt Scanning & Receipt-First (`internal/api/receipts.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `POST /api/v1/receipts/scan` | `write:expenses` (rate-limited) | Multipart `image` (+ optional `group_id`, `currency`); runs AI extraction + deterministic reconciliation; stores receipt BLOB and returns `{receipt_id, image_url, provider, extraction, discrepancies}` (`200`) |
| `GET /api/v1/receipts/{receiptId}/image` | `read:groups` | Streams stored receipt image (`Cache-Control: private, max-age=3600`); accessible to uploader, full group members, or `expense_share_grants` grantees |
| `POST /api/v1/receipts/create-expense` | `write:expenses` + Idem | Atomic Receipt-First or Group-First creation: attaches receipt, creates itemized expense (and optionally auto-creates a new group + placeholders + scoped share link) (`201`) |

### Itemized Expenses, Line Items, Allocations & Finalization (`internal/api/itemized.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `GET /api/v1/expenses/{id}/itemization` | `read:groups` | Returns full itemized breakdown: items, allocation slices, `member_shares`, `progress`, `receipt_image_url`, `active_share_link_count` |
| `PUT /api/v1/expenses/{id}/itemization` | `write:expenses` | Updates `tax_minor`, `tip_minor`, `fee_minor`, `discount_minor`, `extra_charge_mode`, `receipt_id`, and/or replaces `items` |
| `POST /api/v1/expenses/{id}/items` | `write:expenses` + Idem | Appends a line item (`quantity_milli`, `amount_minor`, optional `allocations`) (`201`) |
| `PATCH /api/v1/expenses/{id}/items/{itemId}` | `write:expenses` | Updates item description, quantity, unit price, amount, or position |
| `DELETE /api/v1/expenses/{id}/items/{itemId}` | `write:expenses` | Deletes line item and its allocations |
| `POST /api/v1/expenses/{id}/items/{itemId}/allocations` | `write:expenses` | Adds a quantity slice (`quantity_milli`, `member_ids`) (`201`; `409 OVER_ALLOCATED` if exceeding remaining qty) |
| `PATCH /api/v1/expenses/{id}/allocations/{allocationId}` | `write:expenses` | Updates slice `quantity_milli` and/or `member_ids` |
| `DELETE /api/v1/expenses/{id}/allocations/{allocationId}` | `write:expenses` | Deletes allocation slice |
| `POST /api/v1/expenses/{id}/finalize` | `write:expenses` + Idem | Compiles allocations into `expense_splits` & sets `allocation_status = 'finalized'` (optional `resolve_unallocated`: `none` \| `assign_to_member` \| `split_equally`) |
| `POST /api/v1/expenses/{id}/unfinalize` | `write:expenses` | Reverts finalized itemized expense to `pending` & clears splits (rejects `409 EXPENSE_HAS_SETTLEMENTS` if settled) |

### Scoped Share Links & Collaborative Claiming (`internal/api/claim_links.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `GET /api/v1/expenses/{id}/share-links` | `write:expenses` or `manage:invites` | Lists share links for an itemized expense (full group members only) |
| `POST /api/v1/expenses/{id}/share-links` | `write:expenses` + Idem | Creates 128-bit scoped claim link (`expires_in_hours`, default `336` / 14 days; `0` = never) (`201`) |
| `DELETE /api/v1/expenses/{id}/share-links/{linkId}` | `write:expenses` | Revokes share link (`204`) |
| `GET /api/v1/claim/{token}` | Public / optional auth (rate-limited) | Scoped claim view: expense summary, items, member shares, progress, participants, unclaimed seats, `authenticated`, `can_finalize` (`410` if expired/revoked) |
| `GET /api/v1/claim/{token}/receipt` | Public (rate-limited) | Streams attached receipt image for an active share link |
| `POST /api/v1/claim/{token}/identify` | **Session only** (rate-limited) | Claims `claim_member_id` or joins as new participant (`access_scope = 'expense_only'` for non-group users) and records `expense_share_grants` |
| `POST /api/v1/claim/{token}/allocations` | **Session only** (rate-limited) | Supports `action: "toggle_self"` (1-tap claim) or custom slice creation (`201`); non-managers must include themselves |
| `PATCH /api/v1/claim/{token}/allocations/{allocationId}` | **Session only** (rate-limited) | Supports `action: "join"`, `action: "leave"`, or direct slice edit (scoped to own allocations for non-managers) |
| `DELETE /api/v1/claim/{token}/allocations/{allocationId}` | **Session only** (rate-limited) | Removes caller from slice (deletes slice if empty; managers can delete any slice) |
| `POST /api/v1/claim/{token}/finalize` | **Session only** (rate-limited) | Creator or full-group owner finalizes expense directly from the claim page |

### Settlements (`internal/api/settlements.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `GET /api/v1/groups/{id}/settlements` | `read:balances` | Lists settlements (`?include_voided=true` optional) |
| `POST /api/v1/groups/{id}/settlements` | `write:settlements` + Idem | Modes: `expense_split`, `balance_total`, `partial` (`201`) |
| `POST /api/v1/settlements/{id}/void` (alias `DELETE /api/v1/settlements/{id}`) | `write:settlements` | Atomically voids settlement and rolls back `expense_splits.settled_minor` |

### Balances, Cross-Group Search, Digest & Meta (`internal/api/balances.go`, `openapi.go`)
| Method & Path | Auth / Scope | Notes |
| :--- | :--- | :--- |
| `GET /api/v1/groups/{id}/balances` | `read:balances` | Per-currency `member_balances`, active `transfers`, `simplified_transfers`, `direct_transfers`/`pairwise_transfers`, `unsettled_splits`, plus `unified_summary` (default-currency historical FX converted per-member nets, `owes`/`owed_by`, and `fx_status`) |
| `GET /api/v1/balances/search` | `read:balances` | Cross-group search (`member`, `group_id`, `group`, `currency`, `status=unsettled\|settled\|all`) |
| `GET /api/v1/groups/{id}/digest` | `read:balances` | Compact agent summary: balances, oldest unsettled expenses (w/ `age_days`), recent expenses/settlements, unclaimed seats |
| `GET /api/v1/openapi.json` | Public | Cached OpenAPI 3.1.0 specification |
| `GET /healthz` | Public | DB ping readiness probe (`200` / `503`) |

## Canonical Error Envelope & Codes

All API errors return `{"error": {"code": "...", "message": "...", "details": {...}}}` ([`internal/api/errors.go`](../internal/api/errors.go)):

| HTTP | Codes |
| :--- | :--- |
| `400` | `INVALID_JSON`, `VALIDATION_ERROR`, `INVALID_AMOUNT`, `INVALID_IMAGE`, `UNSUPPORTED_CURRENCY`, `CURRENCY_NOT_ALLOWED`, `NO_PARTICIPANTS`, `DUPLICATE_PARTICIPANT`, `INVALID_PARTICIPANT`, `INVALID_SPLIT_TYPE`, `NOT_ITEMIZED_EXPENSE`, `NO_ITEMS`, `INVALID_ITEM`, `INVALID_QUANTITY`, `INVALID_EXTRA_CHARGE_MODE`, `INVALID_DISCOUNT`, `SPLIT_SUM_MISMATCH`, `PERCENTAGE_SUM_MISMATCH`, `AMOUNT_EXCEEDS_REMAINING` |
| `401` | `UNAUTHORIZED`, `INVALID_CREDENTIALS` |
| `403` | `FORBIDDEN`, `CSRF_INVALID`, `INSUFFICIENT_SCOPE`, `SESSION_REQUIRED`, `CLAIM_IDENTIFICATION_REQUIRED` |
| `404` | `NOT_FOUND`, `INVITE_NOT_FOUND`, `ITEM_NOT_FOUND`, `ALLOCATION_NOT_FOUND`, `RECEIPT_NOT_FOUND`, `SHARE_LINK_NOT_FOUND` |
| `409` | `EMAIL_TAKEN`, `IDEMPOTENCY_CONFLICT`, `MEMBER_HAS_ACTIVITY`, `CANNOT_REMOVE_LAST_OWNER`, `ALREADY_MEMBER`, `SEAT_ALREADY_CLAIMED`, `EXPENSE_HAS_SETTLEMENTS`, `EXPENSE_PENDING_ALLOCATION`, `EXPENSE_ALREADY_FINALIZED`, `OVER_ALLOCATED`, `UNALLOCATED_ITEMS`, `RECEIPT_ALREADY_ATTACHED`, `CANNOT_BULK_CONVERT_ITEMIZED`, `ALREADY_SETTLED`, `OVERPAYMENT`, `ALREADY_VOIDED` |
| `410` | `SHARE_LINK_EXPIRED`, `SHARE_LINK_REVOKED` |
| `413` | `BODY_TOO_LARGE` |
| `429` | `RATE_LIMITED` (includes `Retry-After` header) |
| `500` | `INTERNAL_ERROR` |
| `502` | `RECEIPT_SCAN_FAILED` |
| `503` | `RECEIPT_SCAN_UNAVAILABLE` |
