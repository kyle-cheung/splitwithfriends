# Architecture & Data Model

Receipt Club compiles a Svelte 5 SPA into `web/dist` and embeds it inside a single static Go 1.25 binary (`CGO_ENABLED=0`) backed by pure-Go SQLite (`modernc.org/sqlite`) in WAL mode.

## Directory Layout & Ownership

```text
cmd/server/main.go          # Process entrypoint: slog JSON logger, config, store, HTTP server, graceful shutdown
internal/
  config/                   # Env var loading (PORT, DB_PATH, DB_READ_MAX_OPEN_CONNS, APP_ENV, BASE_URL, SECURE_COOKIES, FX_DISABLED, signup email & Turnstile vars, receipt AI vars)
  domain/                   # Core structs, enums, ISO 4217 currency registry + country map, exact int64 money parsing/formatting
  split/                    # Pure-logic Split Engine (equal/exact/percentage/itemized/backfill) & Ledger/Balances engine
  fx/                       # Historical daily FX providers, singleflight cache service & exact big.Rat conversions
  receipt/                  # Multimodal AI receipt extraction (Gemini/OpenAI/Mock), image validation & deterministic reconciliation
  auth/                     # Users, bcrypt (with constant-time dummy hash), Google OAuth 2.0 + OIDC (PKCE + RS256 JWKS), sessions, scoped swf_ API tokens
  email/                    # Resend client (plain net/http) and the signup code email
  turnstile/                # Cloudflare Turnstile siteverify client (plain net/http)
  store/                    # SQLite writer connection + read-only pool, embedded SQL migrations, transactional persistence
    migrations/
      001_init.sql                 # Initial 10-table schema + indexes
      002_fx_rates.sql             # Historical daily FX rate cache table + pair/date index
      003_itemized_expenses.sql    # Itemized columns/tables, durable share_token, discrete unit claims, receipts, access_scope, share grants + indexes
      004_expense_audit_events.sql # Per-expense immutable audit trail table + hash chain + indexes
      005_group_emoji.sql          # Optional persisted group emoji column (`groups.emoji`)
      006_oauth_identities.sql     # External OAuth/OIDC identities (user_identities) + user_id index
      007_user_default_currency.sql # users.default_currency (prefills new groups)
      008_payment_per_expense.sql  # settlements.expense_id; drops settlement_splits, stored settled amounts, settlement mode & groups.simplify_debts
      009_group_member_archived.sql # Nullable per-member group_members.archived preference (NULL/0/1)
      010_signup_email_verification.sql # pending_signups, signup_email_sends & nullable users.email_verified_at
    audit.go                       # Transactional audit event writer & paginated history query
  api/                      # HTTP router, middleware, rate limiter, idempotency, handlers, OpenAPI 3.1, SPA server
web/
  embed.go                  # //go:embed all:dist -> web.DistFS()
  src/                      # Svelte 5 runes SPA (App.svelte, lib/stores, lib/api, lib/components, styles)
.context/plans/             # Architectural specs & design plans (e.g. spec.md)
docs/                       # Living technical docs (keep in sync with code!)
```

**Dependency direction (strictly acyclic):** `cmd/server` → `internal/api` → `{internal/auth, internal/email, internal/turnstile, internal/fx, internal/store, internal/split, internal/receipt, internal/domain, internal/config}`. `internal/domain` and `internal/split` have zero database or HTTP dependencies; `internal/fx` depends only on `internal/domain` and `internal/store`; `internal/receipt` depends only on `internal/domain` and `internal/config`.

## HTTP Request Pipeline

Wired in [`internal/api/router.go`](../internal/api/router.go) (`NewRouter`). Requests flow outer-to-inner:

```text
Incoming HTTP Request
  1. securityHeadersMiddleware   # X-Content-Type-Options: nosniff, X-Frame-Options: DENY,
                                 # Referrer-Policy: no-referrer, strict CSP (img-src 'self' data: blob:;
                                 # exact Cloudflare Web Analytics beacon hosts in script-src & connect-src;
                                 # challenges.cloudflare.com (Turnstile) in script-src & frame-src only)
  2. accessLogMiddleware         # JSON slog access log (method, canonicalized & redacted path, status, bytes, duration_ms);
                                 # skips healthy GET /healthz (<400);
                                 # canonicalizes path before redacting /join/<tok>, /api/v1/join/<tok>,
                                 # /claim/<tok>, /api/v1/claim/<tok>, /e/<tok>, /api/v1/shared/<tok>,
                                 # /scan/<tok>, /api/v1/scan-handoff/<tok>, /og/e/<tok>, /og/join/<tok>
  3. RecoverMiddleware           # Catches panics -> logs stack with redacted path -> 500 JSON on /api/* & /healthz
  4. routeRateLimitMiddleware    # Per-IP token bucket (proxy-safe clientIP via TRUST_PROXY_HEADERS):
                                 #   /api/v1/auth/{login,signup,register,signup/verify,signup/resend,
                                 #   google/start,google/callback}:                                     20/min, burst 30
                                 #   /api/v1/join/*, /api/v1/claim/*, /api/v1/shared/*,
                                 #   /api/v1/scan-handoff/*, /api/v1/receipt-handoffs:                  30/min, burst 40
                                 #   /api/v1/receipts/scan:                                             15/min, burst 20
                                 #   /api/v1/* (general fallback):                                      120/min, burst 240
  5. Authenticate                # Checks Authorization: Bearer first (401 immediately if invalid/revoked);
                                 # else checks swf_session cookie -> attaches *Principal to context
  6. http.ServeMux               # Method+path dispatch:
                                 #   GET /healthz (SELECT 1 on the read pool, 2s timeout)
                                 #   /api/v1/* (per-route RequireAuth / RequireSession / WithIdempotency)
                                 #   GET /api/v1/openapi.json (cached OpenAPI 3.1.0 spec)
                                 #   GET /og/link.png, /og/e/{token}.png, /og/join/{token}.png (link preview
                                 #   images; per-IP limiter 30/min in the handler, 2 concurrent renders, 8 MiB LRU)
                                 #   / -> NewSPAHandler(distFS)
```

`NewSPAHandler` / `NewSPAHandlerWithAnalytics` ([`internal/api/spa.go`](../internal/api/spa.go)):
- Returns JSON `404` for any unmatched `/api` or `/api/*` path (never serves `index.html` for missing API routes).
- Serves `/assets/*` with `Cache-Control: public, max-age=31536000, immutable`.
- Serves `manifest.webmanifest` as `application/manifest+json` (set explicitly: the runtime image has no MIME table, and `nosniff` is on). The CSP's `default-src 'self'` covers the manifest and `img-src 'self'` the icons.
- Falls back to `index.html` (`Cache-Control: no-cache`) for client-side routes (`/`, `/join/...`, `/e/...`, `/claim/...`, `/scan/...`, etc.), setting `X-Robots-Tag: noindex, nofollow` on secret-token routes (`/join/*`, `/e/*`, `/claim/*`, `/scan/*`, stray `/og/*`).
- Secret-token routes keep none of the `<!--page KEY-->` blocks `web/landingHtml.ts` writes. `LinkPreviews.headTags` puts their title, description and Open Graph tags before `</head>` instead: per-link for live `/e/`, `/claim/` and `/join/` tokens (one read-pool lookup), generic otherwise, and generic once the client's page-lookup budget (60/min per IP, separate from images) runs out. Those pages are `Cache-Control: private, no-store` with no `Last-Modified`. Preview images are drawn in pure Go by [`internal/linkpreview`](../internal/linkpreview/) with embedded Instrument Serif and an Inter subset (OFL, licences in `internal/linkpreview/fonts/`). See [api-and-security.md](api-and-security.md) for the security rules.
- When `CLOUDFLARE_WEB_ANALYTICS_TOKEN` is configured, injects the external Cloudflare Web Analytics `<script type="module" src="https://static.cloudflareinsights.com/beacon.min.js" ...>` before `</body>` on non-secret routes only (always omitted on `/join/*`, `/e/*`, `/claim/*`, `/scan/*`).

Server timeouts in `cmd/server/main.go`: `ReadHeaderTimeout: 10s`, `ReadTimeout: 30s`, `WriteTimeout: 60s` (sized for multimodal AI receipt scans), `IdleTimeout: 120s`, graceful shutdown `10s` on `SIGINT`/`SIGTERM`. `main` delegates to `run() error`, so the store is closed on every exit path, including a shutdown that runs past its deadline (remaining connections are then cut with `srv.Close()`). An invalid `DB_READ_MAX_OPEN_CONNS` stops startup before the database is opened.

## SQLite Storage & Migrations

Managed in [`internal/store/db.go`](../internal/store/db.go):
- **One writer, a bounded read-only pool:**
  - **Writer (`Store.DB()`):** `SetMaxOpenConns(1)` / `SetMaxIdleConns(1)`. Migrations, every write, and every transaction that checks state and then changes it run here, so checks and mutations stay in one transaction and writes are serialised inside the process.
  - **Readers (`Store.ReadDB()`):** a separate `*sql.DB` of up to `DB_READ_MAX_OPEN_CONNS` connections (default `4`, max `32`, idle connections closed after 5 minutes), opened only after migrations finish. Under WAL, readers never wait for the writer and see the last committed state; a read that starts after a commit sees it.
  - **Read-only is enforced by SQLite, not Go:** reader DSNs add `_query_only=1`, which `modernc.org/sqlite` applies after every `_pragma`, for plain paths and `file:` URIs alike, so any write on a reader connection fails with `attempt to write a readonly database`. `sql.TxOptions{ReadOnly: true}` is not enough on its own: this driver ignores it and sends a plain `BEGIN`. `mode=ro` is not used because the driver drops URI parameters from plain paths. The driver honours the first `_query_only` it sees and runs `_pragma`, journal and auto-vacuum parameters before it on every new connection, so reader DSNs keep only an allowlist of caller parameters: the URI options `cache`, `vfs` and `mode`; the driver's connection-local options (`_busy_timeout`/`_timeout`, `_foreign_keys`/`_fk`, `_synchronous`/`_sync`, `_time_format`, `_time_integer_format`, `_timezone`, `_inttotime`, `_texttotime`, `_error_rc`, `_defensive`); and the pragmas `busy_timeout`, `foreign_keys`, `synchronous`, `temp_store`, `cache_size` and `mmap_size`, each only as a single simple pragma (`name(value)` or `name=value` with one bare value; the driver runs the value verbatim, so `;`, quotes, comments or extra tokens drop it). Everything else is dropped, including other pragmas such as `user_version` or `main.journal_mode`, `immutable`, `nolock`, `_txlock` and any caller `_query_only`. Startup checks that a reader reports `query_only=1` and `journal_mode=wal`.
  - **Pragmas:** both pools set `_pragma=foreign_keys(1)`, `_pragma=busy_timeout(5000)` and `_pragma=synchronous(1)` (NORMAL) in the DSN, so a connection reopened after a cancelled query gets them again. WAL is not a DSN parameter: `Open` runs `PRAGMA journal_mode=WAL` once on the writer and fails if SQLite does not report `wal`. The mode is stored in the database file, so readers inherit it. For file databases, caller journal-mode parameters are removed from the writer DSN too, including quoted or schema-qualified names (`"main"."journal_mode"`, `` `journal_mode` ``, `[journal_mode]`) and a `journal_mode` hidden in a later statement of the same value, so a reconnected writer cannot switch the file out of WAL. `file:` URIs are percent-decoded (and an empty or `localhost` authority dropped) before `Open` creates the parent directory, matching the path SQLite opens.
  - **In-memory databases** (`:memory:`, `file::memory:...`, `mode=memory`) cannot share data across two pools and do not support WAL, so `ReadDB()` returns the writer pool. Tests that open `:memory:` therefore behave exactly as before.
  - **Routing:** single-statement reads (group, member, receipt, settlement, FX and share-token lookups) query `readDB`. Reads that need several statements to agree run in one read transaction on `readDB`: `LoadGroupSnapshot` (`GET /api/v1/groups/{id}/snapshot`), `ListExpenses`, `GetExpense`, `GetItemizedExpenseDetail`, `GetSharedExpensePreviewForUser`, `GetExpenseHistoryPage`, `ListExpenseAuditEvents`, `CanUserAccessExpense`, `GetFXRatesBatch`, and both balance handlers in `internal/api/balances.go`. `OpenWithConnector`'s wrapper decorates both pools' connectors, so connector-level instrumentation sees reader-pool queries too. Outside the store, `auth` reads users, sessions and API tokens from `ReadDB()` and keeps the expired-session `DELETE` and the token `last_used_at` `UPDATE` on `DB()`; the idempotency middleware's first key lookup uses `ReadDB()` (after the membership check), and its lookup after a unique-key conflict stays on `DB()`.
  - **Recheck in the write transaction when a reader-pool check gates a write:** a check on `ReadDB()` can read a snapshot from before a concurrent write commits. So the write repeats what matters: `SetItemClaims` and `SetExpenseClaims` take the viewer seat from the handler's access check and confirm it (same member, same scope) inside the write transaction, returning `ErrForbidden` if a `ReleaseSeat` or rescope committed in between; a guest viewer may only toggle their own claim. `LookupAPIToken` stamps `last_used_at` with `WHERE id = ? AND revoked_at IS NULL` and rejects the token unless exactly one row changed, so a token revoked after the lookup read never authenticates.
  - **Compiler help:** store read helpers take `queryExecutor`, which has `QueryContext` and `QueryRowContext` but no `ExecContext`, so a helper that can run on `readDB` cannot write.
  - **Health and shutdown:** `Store.Ping` runs `SELECT 1` on the read pool on purpose, so a long write transaction does not fail `/healthz`. A nil, unopened or closed store returns `store.ErrStoreClosed`, as does a writer pool closed on its own: `Ping` probes the writer with an already-cancelled context, and `database/sql` reports a closed pool before it looks at the context or takes a connection, so the probe never waits behind a write transaction. `Store.Close` closes the reader pool completely and then the writer, so the writer is the last connection and can checkpoint and remove the `-wal` file. Calls are serialised by a mutex: concurrent or repeated calls wait for the first and return its result.
  - **Rollback to one pool:** set `DB_READ_MAX_OPEN_CONNS=0` and restart. Reads then go through the single writer connection, as before this change (`ReadDB()` returns `DB()`). Nothing in the schema or data changes, so you can switch back and forth with a restart.
- **Reader pool sizing (mixed-load benchmark):** Benchmarked by copying a seeded WAL database (50 groups × 6 members × 40 expenses, some itemized, some paid) for each layout and running the database work of API requests from 2 clients per CPU: 80% reads (60% group open = group + members + balance snapshot + expense list, 15% expense open, 5% group list) and 20% writes (12% new expense, 4% edit, 4% payment), failing on any lock error, unexpected error, or non-zero-sum group balance. Medians of 3 runs, 4,000 requests per run, Apple M4 (10 cores), macOS, Go 1.25.4, modernc.org/sqlite v1.58.0, local SSD:

  | Layout | GOMAXPROCS | Requests/s | Read p50 / p95 / p99 (ms) | Write p50 / p95 / p99 (ms) |
  | :--- | ---: | ---: | :--- | :--- |
  | One pool (`0`) | 2 | 854 | 5.4 / 11.2 / 15.1 | 1.5 / 5.0 / 7.3 |
  | 1 reader | 2 | 1,017 | 4.8 / 9.3 / 11.8 | 0.4 / 2.4 / 4.1 |
  | 4 readers (default) | 2 | 1,481 | 3.3 / 6.6 / 8.4 | 0.8 / 2.4 / 3.4 |
  | 8 readers | 2 | 1,594 | 3.1 / 6.1 / 7.6 | 0.7 / 2.3 / 3.3 |
  | One pool (`0`) | 10 | 907 | 23.2 / 56.1 / 72.6 | 7.0 / 27.2 / 40.4 |
  | 1 reader | 10 | 907 | 24.7 / 59.4 / 77.9 | 0.6 / 12.0 / 23.3 |
  | 4 readers (default) | 10 | 1,429 | 14.8 / 37.6 / 48.4 | 1.2 / 7.9 / 14.2 |
  | 8 readers | 10 | 1,454 | 17.2 / 31.1 / 39.1 | 1.8 / 7.2 / 12.3 |

  Every run had zero lock errors and conserved every group's ledger. Four readers give about 1.6–1.7× the throughput of one pool and roughly halve write latency, because reads no longer queue for the writer. One reader mainly helps writes. Eight readers add 2–8% over four in these 4,000-request runs, but in the longer 20,000-request runs at GOMAXPROCS 2 four readers beat eight (988 vs 904 requests/s, read p95 10.2 vs 11.1 ms): the pure-Go SQLite build is CPU-bound, so readers beyond the CPU count queue on the CPU and can cost throughput on small containers. That is why the default is `4`, and why raising it past the container's vCPU count is not recommended. Latencies at GOMAXPROCS 10 are higher because 20 clients share the pools. These are in-process store numbers, not HTTP numbers, and a Railway volume is slower than a local SSD, so compare layouts rather than reading them as capacity. The 20,000-request runs (groups grow larger, so absolute numbers are lower; the GOMAXPROCS 10 eight-reader case did not finish) otherwise ranked the layouts the same way.
- **Embedded migrations:** `//go:embed migrations/*.sql` runs pending files alphabetically inside per-file transactions, tracked in `schema_migrations(version, applied_at)`. Before applying pending migrations, the runner executes `PRAGMA foreign_keys=OFF;` outside transactions so SQLite table rebuilds (e.g., rebuilding `expenses` in `003_itemized_expenses.sql`) succeed cleanly, then immediately re-enables `PRAGMA foreign_keys=ON;` and validates `PRAGMA foreign_key_check;` (aborting startup if any violation exists).
- **Back up before deploying `008_payment_per_expense.sql`:** it is one-way. It drops the old settlement allocations and stored paid amounts, and the previous binary cannot read the new schema, so rolling back means restoring the matching database file along with the old binary.
- **IDs:** `store.NewID(prefix)` generates 96-bit cryptographically random URL-safe IDs (`usr_`, `tok_`, `grp_`, `mem_`, `exp_`, `stl_`, `itm_`, `rcp_`, `evt_`).

## Relational Schema (19 Tables Across 10 Migrations)

Defined in [`internal/store/migrations/001_init.sql`](../internal/store/migrations/001_init.sql), [`internal/store/migrations/002_fx_rates.sql`](../internal/store/migrations/002_fx_rates.sql), [`internal/store/migrations/003_itemized_expenses.sql`](../internal/store/migrations/003_itemized_expenses.sql), [`internal/store/migrations/004_expense_audit_events.sql`](../internal/store/migrations/004_expense_audit_events.sql), [`internal/store/migrations/005_group_emoji.sql`](../internal/store/migrations/005_group_emoji.sql), [`internal/store/migrations/006_oauth_identities.sql`](../internal/store/migrations/006_oauth_identities.sql), [`internal/store/migrations/007_user_default_currency.sql`](../internal/store/migrations/007_user_default_currency.sql), [`internal/store/migrations/008_payment_per_expense.sql`](../internal/store/migrations/008_payment_per_expense.sql), [`internal/store/migrations/009_group_member_archived.sql`](../internal/store/migrations/009_group_member_archived.sql), and [`internal/store/migrations/010_signup_email_verification.sql`](../internal/store/migrations/010_signup_email_verification.sql) (`schema_migrations` plus 18 application tables):

```text
users (1) ──< user_identities (provider, provider_subject)
      (1) ──< sessions
      (1) ──< api_tokens
      (1) ──< idempotency_keys
      (1) ──< group_members (nullable user_id, access_scope) >── (1) groups
                                                                       │
                  ┌────────────────────────────────────────────────────┴────────────────────┐
                  ▼                                                                         ▼
              expenses (nullable share_token, deleted_at) ◄─── nullable expense_id ─── settlements (voided_at)
                  ├──< expense_splits (PK: expense_id, member_id)
                  ├──< expense_items ──< expense_item_claims (PK: item_id, unit_index, member_id)
                  ├──< expense_receipts (receipt image BLOB + extraction_json)
                  ├──< expense_share_grants (PK: expense_id, member_id)
                  └──< expense_audit_events (immutable per-expense hash-chained log)

pending_signups, signup_email_sends (standalone: no user exists yet)
```

| Table | Purpose & Key Columns |
| :--- | :--- |
| `users` | Registered accounts (`id`, `name`, `email` UNIQUE, `password_hash` — empty string for SSO-only accounts, `payment_method`, `payment_handle`, `default_currency` ISO code used to prefill new groups, `email_verified_at`, `NULL` for password accounts created without an emailed code). |
| `user_identities` | Linked OAuth/OIDC identities (`id` `oid_`, `provider` `'google'`, `provider_subject`, `user_id` FK → `users(id)`, `email`, `UNIQUE(provider, provider_subject)`). |
| `pending_signups` | Email signups waiting for their code: email, name, bcrypt password hash, optional payout details, currency, `code_hash`, `attempts`, `code_expires_at`, `resend_at`. Keyed by `id_hash`, the hash of a random verification ID, **never by email**, so two signups for one address never share a code. Deleted once verified; otherwise expires after 1 hour and is cleared when new signups arrive. |
| `signup_email_sends` | One row per code emailed (`email`, `sent_at`), kept for an hour to enforce the 5-per-hour limit per address. |
| `sessions` | Browser sessions keyed by SHA-256 `token_hash` (`user_id`, `csrf_token`, `expires_at`). |
| `api_tokens` | Scoped personal access tokens (`id`, `user_id`, `name`, `token_prefix`, `token_hash` UNIQUE, `scopes` JSON array, `last_used_at`, `revoked_at`). |
| `idempotency_keys` | Cached POST responses keyed by `(key, user_id)` storing `(method, path, response_code, response_body)`. |
| `groups` | Spend groups (`id`, `name`, `emoji` optional persisted icon / `''` for auto-inferred, `default_currency`, `available_currencies` JSON array, `default_split_type`, `invite_token` UNIQUE, `created_by`). |
| `group_members` | **Indirection layer for placeholder seats & scoped guests.** Every expense payer, split participant, item claimant, and settlement party references `group_members.id` — **never `users.id` directly**. Unclaimed placeholders have `user_id = NULL` and `claimed_at = NULL`; claiming a seat sets `user_id` & `claimed_at` atomically without rewriting historical records. `access_scope` (`'group'` \| `'expense_only'`) isolates legacy share-link guests from full group access; bill links now join the group with `'group'` and create no new `'expense_only'` rows. `archived` (`NULL` = no choice / auto-archive after 45 quiet days, `0` = active, `1` = archived; cleared to `NULL` by `ReleaseSeat`) stores each member's private archive preference and is never exposed in member DTOs. `UNIQUE(group_id, user_id)` prevents duplicate membership while allowing multiple NULL placeholder rows. |
| `expenses` | Expense headers (`paid_currency`, `paid_amount_minor`, `settle_currency`, `settle_amount_minor`, optional `fx_rate_micros` & `fx_source`, `paid_by_member_id`, `split_type` in `equal`/`exact`/`percentage`/`itemized`, `split_scope`, itemized columns `subtotal_minor`, `tax_minor`, `tip_minor`, `fee_minor`, `discount_minor`, nullable UNIQUE `share_token` for 1-click expense sharing, `expense_date` `YYYY-MM-DD`, `deleted_at`). |
| `expense_splits` | Per-member shares (`share_minor`, optional `input_value_minor` for exact/bps). Replaced as a set on every edit, for all split types including `itemized`. Holds no payment state; `paid_minor` in API responses is summed from `settlements`. |
| `expense_items` | Itemized receipt line items (`id` `itm_`, `expense_id`, `position`, `description`, discrete integer `quantity >= 1`, optional `unit_price_minor`, `amount_minor`). |
| `expense_item_claims` | Discrete unit-level member claims on a line item (`PK: item_id, unit_index, member_id`, with `unit_index >= 1` within `1..quantity`). |
| `expense_receipts` | Uploaded receipt images & AI extraction snapshots (`id` `rcp_`, nullable `expense_id` & `group_id`, `uploaded_by`, `content_type`, `size_bytes`, `image_data` BLOB, `extraction_json`). Served with `Cache-Control: private, no-store`; unattached/orphaned uploads are periodically cleaned up so abandoned scans do not accumulate unbounded BLOB storage. |
| `expense_share_grants` | Per-expense access grants for legacy share-link guests (`PK: expense_id, member_id`, `granted_at`), binding `expense_only` members strictly to the granted expense. Bill-link joins no longer write grants; reset and seat release still revoke them. |
| `settlements` | Payments between members (`from_member_id`, `to_member_id`, `currency`, `amount_minor`, optional `expense_id` naming the expense it was for, `payment_method`, `note`, `voided_at`). |
| `fx_rates` | Local historical daily FX rate cache keyed by `(rate_date, base_currency, quote_currency)` storing exact decimal string `rate_decimal`, `source`, and `fetched_at` (`002_fx_rates.sql`). |
| `expense_audit_events` | Immutable per-expense change & payment history (`seq INTEGER PRIMARY KEY AUTOINCREMENT`, `id TEXT NOT NULL UNIQUE`, `group_id`, `expense_id`, `actor_user_id`, `actor_member_id`, `actor_name_snapshot`, `auth_method`, `action` constrained to `created`/`updated`/`bulk_updated`/`deleted`/`restored`/`backfilled`/`split_settled`/`settlement_voided`, `changes_json`, `prev_hash`, `event_hash`, `created_at`) (`004_expense_audit_events.sql`). Foreign keys use `ON DELETE CASCADE` for `group_id`/`expense_id` and `ON DELETE SET NULL` for `actor_user_id`/`actor_member_id` so history survives actor removal via `actor_name_snapshot`. Per-expense SHA-256 hash chain (`prev_hash` → `event_hash`, verified via `VerifyExpenseAuditChain`) plus `BEFORE UPDATE` trigger `trg_expense_audit_events_no_update` enforce append-only immutability while still allowing FK `ON DELETE SET NULL` transitions on `actor_user_id`/`actor_member_id`. Written transactionally via [`internal/store/audit.go`](../internal/store/audit.go) (`WithAuditActor` + `insertAuditEventTx`). |

**Indexes:**
- `001_init.sql`: `idx_group_members_group_id`, `idx_group_members_user_id`, `idx_expenses_group_date`, `idx_expense_splits_member_id`, `idx_settlements_group_created`, `idx_sessions_user_id`.
- `002_fx_rates.sql`: `idx_fx_rates_pair_date`.
- `003_itemized_expenses.sql`: `idx_expense_items_expense_pos`, `idx_expense_item_claims_member_id`, `idx_expense_receipts_expense_id`, `idx_expense_receipts_group_id`, `idx_expense_share_grants_member_id`.
- `004_expense_audit_events.sql`: `idx_expense_audit_events_expense_seq` `(expense_id, seq DESC)`, `idx_expense_audit_events_group_id` `(group_id)`.
- `006_oauth_identities.sql`: `idx_user_identities_user_id`.
- `008_payment_per_expense.sql`: `idx_settlements_expense_id`.
- `010_signup_email_verification.sql`: `idx_pending_signups_created_at`, `idx_signup_email_sends_email` `(email, sent_at)`.

## Railway Deployment & Scaling to Postgres

- **Build & Runtime ([`Dockerfile`](../Dockerfile), [`railway.toml`](../railway.toml)):**
  - 3-stage Docker build: `node:24-alpine` (`npm run build`) → `golang:1.25-alpine` (`CGO_ENABLED=0 go build -trimpath -ldflags="-s -w"`) → `alpine:3.21`, with the server running as non-root `app` (`uid 10001`). The runtime image also carries the OFL licences of the fonts embedded for link previews, in `/app/licenses/fonts/`.
  - **Volume ownership ([`docker-entrypoint.sh`](../docker-entrypoint.sh)):** Railway mounts volumes as `root` at container start, which hides the image's `/data` ownership. The container therefore starts as root, and the entrypoint gives `app` only the `DB_PATH` directory and the SQLite files (`split.db`, `-wal`, `-shm`, `-journal`), then uses `su-exec` to `exec` the server as `app`, so the server is PID 1 and receives `SIGTERM`. If `DB_PATH` is not absolute or a path cannot be made writable, startup stops with a `docker-entrypoint:` error naming it.
  - **Deploying:** leave the Railway start command unset; an override can bypass the entrypoint and run the server as root. `RAILWAY_RUN_UID` is not needed. To remove a temporary `RAILWAY_RUN_UID=0`, deploy this image first, then delete the variable and redeploy; existing root-owned database files are fixed at startup. Do not set it to a non-root UID, because the entrypoint then cannot fix ownership.
  - **Verifying:** `/healthz` returns `200` even when the database is read-only, so also confirm that a login succeeds. `make test-container` checks the production image against fresh and populated root-owned volumes (requires Docker).
  - Persistent Railway volume mounted at `/data` (`DB_PATH=/data/split.db`, `PORT=8080`, `APP_ENV=production`).
  - Healthcheck: `GET /healthz` (`healthcheckTimeout = 30`, `restartPolicyType = "ON_FAILURE"`).
- **Environment variables ([`internal/config/config.go`](../internal/config/config.go)):**
  - **Core:** `PORT` (default `8080`), `DB_PATH` (default `./data/split.db`; a plain path or a `file:` URI. A `?` starts DSN parameters, so a file name containing a literal `?` must be written as a `file:` URI with `%3F`, e.g. `file:/data/a%3Fb.db`), `DB_READ_MAX_OPEN_CONNS` (default `4`; `1`–`32` sizes the read-only pool, `0` shares the writer connection, anything else stops startup), `APP_ENV` (`development` | `production`), `BASE_URL` (used for `/join/...` invite, `/e/...` shared expense, and Google OAuth callback URLs; defaults to `http://localhost:<PORT>` when unset), `SECURE_COOKIES` (defaults `true` in `production`), `FX_DISABLED` (defaults `false`; disables live outbound FX fetches and uses SQLite cache only; automatically disabled when `APP_ENV=test`), `TRUST_PROXY_HEADERS` (`auto` | `cloudflare` | `xff` | `none`, default `auto` — `auto`/`xff` picks the rightmost public IP in `X-Forwarded-For` to defeat left-side spoofing while skipping internal proxy hops; `cloudflare` trusts `CF-Connecting-IP`), `CLOUDFLARE_WEB_ANALYTICS_TOKEN` (optional — enables manual Cloudflare Web Analytics beacon injection on non-secret SPA routes; leave Cloudflare automatic setup disabled so `/join/*`, `/e/*`, `/claim/*` are never tracked).
  - **Auth & Google SSO:** `GOOGLE_CLIENT_ID` & `GOOGLE_CLIENT_SECRET` (optional — enables Google OAuth 2.0 + OIDC PKCE when both are set; hidden otherwise), `AUTH_PASSWORD_ENABLED` (default `true`; set `false` to restrict sign-in/sign-up to Google SSO only).
  - **Email signup codes:** `RESEND_API_KEY`, `EMAIL_FROM`, `TURNSTILE_SITE_KEY`, `TURNSTILE_SECRET_KEY`, plus optional `RESEND_BASE_URL` (default `https://api.resend.com`) / `TURNSTILE_BASE_URL` (default `https://challenges.cloudflare.com`) overrides for local stand-ins. What is set decides how email signup behaves:

    | Set | Email signup |
    | :--- | :--- |
    | None | No code; the account is created right away (`201`). Logs a warning in production |
    | `RESEND_API_KEY` and `EMAIL_FROM` | Code required, no bot check. Logs a warning in production |
    | Those plus `TURNSTILE_SITE_KEY` and `TURNSTILE_SECRET_KEY` | Code and bot check |
    | Any other combination | `503 SIGNUP_UNAVAILABLE`, with a startup error naming the missing variable. Login and Google sign-in keep working |

  - **Receipt AI Extraction:** `RECEIPT_AI_PROVIDER` (`auto` | `gemini` | `openai` | `mock`, default `auto` — selects Gemini if `GEMINI_API_KEY` is set, else OpenAI if `OPENAI_API_KEY` is set, else returns `503 RECEIPT_SCAN_UNAVAILABLE`), `GEMINI_API_KEY`, `GEMINI_MODEL` (default `gemini-3.5-flash-lite`), `OPENAI_API_KEY`, `OPENAI_MODEL` (default `gpt-4o-mini`), `RECEIPT_SCAN_TIMEOUT_SECONDS` (default `30`, clamped `5–55` to stay cleanly inside the HTTP server's `WriteTimeout: 60s`), `RECEIPT_MAX_UPLOAD_BYTES` (default `5242880` / 5 MiB, clamped `256 KiB–5 MiB`, aligned with `http.MaxBytesReader`), `RECEIPT_USER_DAILY_LIMIT` (default `50`, clamped `1–1000`), `RECEIPT_GLOBAL_DAILY_LIMIT` (default `500`, clamped `0–100000`, `0` disables global cap), plus optional `GEMINI_BASE_URL` / `OPENAI_BASE_URL` overrides.
- **When to stay on SQLite vs. move to Postgres:**
  - SQLite WAL on a single Railway service + volume easily handles personal, friend-group, and small public deployments (thousands of groups, sub-millisecond reads, zero external DB ops).
  - Migrate `internal/store` to Postgres **only** if you need multi-replica horizontal scaling behind a load balancer, zero-downtime rolling deploys with concurrent writers across instances, or heavy concurrent write throughput (>~500 write tx/sec).
