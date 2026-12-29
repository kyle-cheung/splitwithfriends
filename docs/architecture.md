# Architecture & Data Model

SplitWithFriends compiles a Svelte 5 SPA into `web/dist` and embeds it inside a single static Go 1.25 binary (`CGO_ENABLED=0`) backed by pure-Go SQLite (`modernc.org/sqlite`) in WAL mode.

## Directory Layout & Ownership

```text
cmd/server/main.go          # Process entrypoint: slog JSON logger, config, store, HTTP server, graceful shutdown
internal/
  config/                   # Env var loading (PORT, DB_PATH, APP_ENV, BASE_URL, SECURE_COOKIES, FX_DISABLED)
  domain/                   # Core structs, enums, 15-currency registry, exact int64 money parsing/formatting
  split/                    # Pure-logic Split Engine (equal/exact/percentage/backfill) & Ledger/Balances engine
  fx/                       # Historical daily FX providers, singleflight cache service & exact big.Rat conversions
  auth/                     # Users, bcrypt (with constant-time dummy hash), sessions, scoped swf_ API tokens
  store/                    # SQLite connection, embedded SQL migrations, transactional persistence
    migrations/001_init.sql     # Initial 10-table schema + indexes
    migrations/002_fx_rates.sql # Historical daily FX rate cache table + pair/date index
  api/                      # HTTP router, middleware, rate limiter, idempotency, handlers, OpenAPI 3.1, SPA server
web/
  embed.go                  # //go:embed all:dist -> web.DistFS()
  src/                      # Svelte 5 runes SPA (App.svelte, lib/stores, lib/api, lib/components, styles)
.context/plans/             # Architectural specs & design plans (e.g. spec.md)
docs/                       # Living technical docs (keep in sync with code!)
```

**Dependency direction (strictly acyclic):** `cmd/server` → `internal/api` → `{internal/auth, internal/fx, internal/store, internal/split, internal/domain, internal/config}`. `internal/domain` and `internal/split` have zero database or HTTP dependencies. `internal/fx` depends only on `internal/domain` and `internal/store`.

## HTTP Request Pipeline

Wired in [`internal/api/router.go`](../internal/api/router.go) (`NewRouter`). Requests flow outer-to-inner:

```text
Incoming HTTP Request
  1. securityHeadersMiddleware   # X-Content-Type-Options: nosniff, X-Frame-Options: DENY,
                                 # Referrer-Policy: no-referrer, strict CSP
  2. accessLogMiddleware         # JSON slog access log (method, redacted path, status, bytes, duration_ms);
                                 # skips healthy GET /healthz (<400); redacts /join/<tok> & /api/v1/join/<tok>
  3. RecoverMiddleware           # Catches panics -> logs stack with redacted path -> 500 JSON on /api/* & /healthz
  4. routeRateLimitMiddleware    # Per-IP token bucket (X-Forwarded-For / RemoteAddr):
                                 #   /api/v1/auth/{login,signup,register}: 20/min, burst 30
                                 #   /api/v1/join/*:                       30/min, burst 40
  5. Authenticate                # Checks Authorization: Bearer first (401 immediately if invalid/revoked);
                                 # else checks swf_session cookie -> attaches *Principal to context
  6. http.ServeMux               # Method+path dispatch:
                                 #   GET /healthz (DB ping)
                                 #   /api/v1/* (per-route RequireAuth / RequireSession / WithIdempotency)
                                 #   GET /api/v1/openapi.json (cached OpenAPI 3.1.0 spec)
                                 #   / -> NewSPAHandler(distFS)
```

`NewSPAHandler` ([`internal/api/spa.go`](../internal/api/spa.go)):
- Returns JSON `404` for any unmatched `/api` or `/api/*` path (never serves `index.html` for missing API routes).
- Serves `/assets/*` with `Cache-Control: public, max-age=31536000, immutable`.
- Falls back to `index.html` (`Cache-Control: no-cache`) for client-side routes (`/`, `/join/...`, etc.).

Server timeouts in `cmd/server/main.go`: `ReadHeaderTimeout: 10s`, `ReadTimeout: 30s`, `WriteTimeout: 30s`, `IdleTimeout: 120s`, graceful shutdown `10s` on `SIGINT`/`SIGTERM`.

## SQLite Storage & Migrations

Managed in [`internal/store/db.go`](../internal/store/db.go):
- **Single-writer serialization:** `db.SetMaxOpenConns(1)` and `db.SetMaxIdleConns(1)` serialize SQLite writes cleanly inside one process and guarantee connection-scoped pragmas never drift across pooled connections.
- **Pragmas applied on open:**
  - `PRAGMA journal_mode=WAL;`
  - `PRAGMA foreign_keys=ON;`
  - `PRAGMA busy_timeout=5000;`
  - `PRAGMA synchronous=NORMAL;`
- **Embedded migrations:** `//go:embed migrations/*.sql` runs alphabetically inside per-file transactions, tracked in `schema_migrations(version, applied_at)`.
- **IDs:** `store.NewID(prefix)` generates 96-bit cryptographically random URL-safe IDs (`usr_`, `tok_`, `grp_`, `mem_`, `exp_`, `stl_`).

## Relational Schema (11 Core Tables)

Defined in [`internal/store/migrations/001_init.sql`](../internal/store/migrations/001_init.sql) and [`internal/store/migrations/002_fx_rates.sql`](../internal/store/migrations/002_fx_rates.sql):

```text
users (1) ──< sessions
      (1) ──< api_tokens
      (1) ──< idempotency_keys
      (1) ──< group_members (nullable user_id!) >── (1) groups
                                                        │
                     ┌──────────────────────────────────┴────────────────────┐
                     ▼                                                       ▼
                 expenses (soft-deleted via deleted_at)                 settlements (voided via voided_at)
                     │                                                       │
                     ▼                                                       ▼
               expense_splits (PK: expense_id, member_id) ◄──────── settlement_splits (FK -> expense_splits)
```

| Table | Purpose & Key Columns |
| :--- | :--- |
| `users` | Registered accounts (`id`, `name`, `email` UNIQUE, `password_hash`, `payment_method`, `payment_handle`). |
| `sessions` | Browser sessions keyed by SHA-256 `token_hash` (`user_id`, `csrf_token`, `expires_at`). |
| `api_tokens` | Scoped personal access tokens (`id`, `user_id`, `name`, `token_prefix`, `token_hash` UNIQUE, `scopes` JSON array, `last_used_at`, `revoked_at`). |
| `idempotency_keys` | Cached POST responses keyed by `(key, user_id)` storing `(method, path, response_code, response_body)`. |
| `groups` | Spend groups (`id`, `name`, `default_currency`, `available_currencies` JSON array, `default_split_type`, `simplify_debts` 0/1, `invite_token` UNIQUE, `created_by`). |
| `group_members` | **Indirection layer for placeholder seats.** Every expense payer, split participant, and settlement party references `group_members.id` — **never `users.id` directly**. Unclaimed placeholders have `user_id = NULL` and `claimed_at = NULL`; claiming a seat sets `user_id` & `claimed_at` atomically without rewriting any historical expenses or splits. `UNIQUE(group_id, user_id)` prevents duplicate membership while allowing multiple NULL placeholder rows. |
| `expenses` | Expense headers (`paid_currency`, `paid_amount_minor`, `settle_currency`, `settle_amount_minor`, optional `fx_rate_micros` & `fx_source`, `paid_by_member_id`, `split_type`, `split_scope`, `expense_date` `YYYY-MM-DD`, `deleted_at`). |
| `expense_splits` | Per-member allocations (`share_minor`, optional `input_value_minor` for exact/bps, `settled_minor` constrained `0 <= settled_minor <= share_minor`, `settled_at`). |
| `settlements` | Recorded repayments (`from_member_id`, `to_member_id`, `currency`, `amount_minor`, `mode`, `payment_method`, `note`, `voided_at`). |
| `settlement_splits` | Join table attributing a settlement's `amount_minor` across specific `(expense_id, member_id)` rows so voiding rolls back exact `settled_minor` values. |
| `fx_rates` | Local historical daily FX rate cache keyed by `(rate_date, base_currency, quote_currency)` storing exact decimal string `rate_decimal`, `source`, and `fetched_at` (`002_fx_rates.sql`). |

**Indexes:** `idx_group_members_group_id`, `idx_group_members_user_id`, `idx_expenses_group_date`, `idx_expense_splits_member_id`, `idx_settlements_group_created`, `idx_sessions_user_id`, `idx_fx_rates_pair_date`.

## Railway Deployment & Scaling to Postgres

- **Build & Runtime ([`Dockerfile`](../Dockerfile), [`railway.toml`](../railway.toml)):**
  - 3-stage Docker build: `node:24-alpine` (`npm run build`) → `golang:1.25-alpine` (`CGO_ENABLED=0 go build -trimpath -ldflags="-s -w"`) → `alpine:3.21` running as non-root `app` (`uid 10001`).
  - Persistent Railway volume mounted at `/data` (`DB_PATH=/data/split.db`, `PORT=8080`, `APP_ENV=production`).
  - Healthcheck: `GET /healthz` (`healthcheckTimeout = 30`, `restartPolicyType = "ON_FAILURE"`).
- **Environment variables ([`internal/config/config.go`](../internal/config/config.go)):**
  - `PORT` (default `8080`), `DB_PATH` (default `./data/split.db`), `APP_ENV` (`development` | `production`), `BASE_URL` (used for invite URLs; defaults to `http://localhost:<PORT>` when unset), `SECURE_COOKIES` (defaults `true` in `production`), `FX_DISABLED` (defaults `false`; disables live outbound FX fetches and uses SQLite cache only; automatically disabled when `APP_ENV=test`).
- **When to stay on SQLite vs. move to Postgres:**
  - SQLite WAL on a single Railway service + volume easily handles personal, friend-group, and small public deployments (thousands of groups, sub-millisecond reads, zero external DB ops).
  - Migrate `internal/store` to Postgres **only** if you need multi-replica horizontal scaling behind a load balancer, zero-downtime rolling deploys with concurrent writers across instances, or heavy concurrent write throughput (>~500 write tx/sec).
