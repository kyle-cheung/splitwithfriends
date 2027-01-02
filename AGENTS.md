# Receipt Club — Agent & Contributor Guide

Self-hosted group expense splitting web app and agent-friendly REST API.
**Stack:** Go 1.25 (`net/http` `ServeMux`) + pure-Go SQLite WAL (`modernc.org/sqlite`) + Svelte 5 (runes, Vite 6, TypeScript) embedded into a single static binary via `//go:embed all:dist` and deployed on Railway.

## Quick Commands

```bash
# Run API (port 8080) and Vite dev server (port 5173, proxies /api and /healthz -> :8080)
make dev-api
make dev-web

# Typecheck Svelte + TypeScript
cd web && npm run check

# Run the mobile e2e suite (Playwright WebKit, iPhone 14 Pro). It tests the web/dist you built and never builds
# it for you. Starts its own server and temp database on free ports, so several can run at once.
cd web && npx playwright install webkit   # once per machine
cd web && npm run build && npm run test:e2e

# Run full Go test suite with race detector
go test -race ./...

# Build embedded production binary (builds web/dist first, then CGO_ENABLED=0 Go binary)
make build
```

## Topic Index (Where to Read Before Touching Code)

Read only the doc(s) relevant to your task instead of loading the entire repository:

| Task Area | Read First | Key Source Files |
| :--- | :--- | :--- |
| Server bootstrap, middleware, DB schema, migrations, Railway deploy | [`docs/architecture.md`](docs/architecture.md) | `cmd/server/main.go`, `internal/config/config.go`, `internal/api/router.go`, `internal/store/db.go`, `internal/store/migrations/`, `internal/store/audit.go`, `Dockerfile`, `railway.toml` |
| Currencies, split math, balances, settlements, seat claiming & backfill | [`docs/financial-model.md`](docs/financial-model.md) | `internal/domain/currency.go`, `internal/split/split.go`, `internal/split/ledger.go`, `internal/store/expenses.go`, `internal/store/settlements.go`, `internal/store/invites.go`, `web/src/lib/currency.ts` |
| Auth (sessions/CSRF vs Bearer tokens), scopes, rate limits, security hardening, `/api/v1` routes & error codes | [`docs/api-and-security.md`](docs/api-and-security.md) | `internal/auth/auth.go`, `internal/api/middleware.go`, `internal/api/idempotency.go`, `internal/api/errors.go`, `internal/api/*_handlers.go`, `internal/api/openapi.go` |
| Svelte 5 UI, design system (palette, colour rules, tokens), `PopoverSelect`, shortcuts, payment helpers, mobile sheets & Back button, Landing Page & phone demo | [`docs/frontend-and-ux.md`](docs/frontend-and-ux.md) | `web/src/App.svelte`, `web/src/lib/components/landing/`, `web/src/lib/landing/`, `web/src/lib/stores/app.svelte.ts`, `web/src/styles/tokens.css`, `web/src/styles/landing-tokens.css`, `web/src/lib/components/LogoMark.svelte`, `web/src/lib/components/PopoverSelect.svelte`, `web/src/lib/components/Sheet.svelte`, `web/src/lib/overlays/`, `web/src/lib/payments.ts`, `web/e2e/`, `web/src/lib/components/SettleModal.svelte`, `web/src/lib/components/ExpenseChangeHistory.svelte`, `web/src/lib/time.ts` |

## Non-Negotiable Invariants

1. **Exact Integer Money Only:** All amounts are `int64` minor units (`*_minor`), never floating-point. Positive amounts are capped at `domain.MaxAmountMinor` (`1_000_000_000_000_000`). Keep Go (`ParseAmountToMinor`) and TypeScript (`parseToMinor` with `BigInt`) parsing semantics in lockstep, including 0-decimal currencies (`VND`, `JPY`, `KRW`, `IDR`, `TWD`).
2. **Financial Integrity & Ledger Conservation:**
   - Per currency, `SUM(net_by_member)` MUST equal `0` (`paid - owed_shares + settlements_sent - settlements_received`).
   - **One ledger:** `split.ComputeGroupBalances` is the only answer to who owes whom. A settlement's optional `expense_id` says what the payment was for and never affects balances.
   - **Never store paid state on an expense.** `paid_minor` is summed on read from active settlements, and is never shown as "unpaid" or "owes": someone with `paid_minor = 0` may still be square.
   - Expenses with payments stay editable and deletable. The payment stays in the ledger, and the UI warns first.
   - Enforce the two payment limits in `CreateSettlement` (`409 OVERPAYMENT`, `409 ALREADY_SETTLED`).
3. **Security & Trust Boundaries:**
   - Never expose `invite_token` in general group DTOs (`GET /groups`, `GET /groups/{id}`) or access/panic logs (`redactLogPath` replaces `/join/<token>` and `/api/v1/join/<token>` with `[redacted]`).
   - Verify group membership on every group, member, expense, settlement, balance, digest, and **idempotency replay** check (before reading `idempotency_keys`).
   - Keep `PATCH /api/v1/auth/me`, `POST /api/v1/join/{token}`, and `/api/v1/tokens*` strictly **session-only** (`RequireSession`); never allow Bearer tokens there.
   - Sanitize external payment handles and only pass numeric amounts to Venmo/Cash App deep links when `currency == "USD"`.
4. **UI & Interaction Contract:**
   - **Zero native `<select>` elements** anywhere in `web/src/` — always use `PopoverSelect.svelte`.
   - Use natural **Arrow keys (`↑`/`↓`)** for table navigation — **no `J`/`K` shortcuts**.
   - **No expense categories** and **no top KPI summary banner** above the expense table.
   - **Colours come from tokens**, never hex values in a component, and follow the [colour rules](docs/frontend-and-ux.md#design-system). Solid blue is only for the main button and whatever is open or focused.
   - Enforce `group.available_currencies` in pickers and backend store validation.

## Testing Discipline (No Redundant or Code-Restating Tests)

Write tests that catch real regressions in invariants, security boundaries, concurrency, and user-visible behavior—never change-detector tests that mirror Go, Svelte, CSS, or static copy:

- **Do not mirror constants, literals, or schemas:** Never assert hardcoded default config strings/model names, prompt substrings, static `openapi.go` path maps, token-for-token CSP strings (assert security invariants like no `*`/`unsafe-eval` instead), hardcoded SQLite table/index inventories, or static currency/country lookup tables.
- **Do not test CSS tokens, pixel geometry, or copy in Playwright:** Never assert computed RGB colors (`--bg-subtle`, `--pos-ink`), `border-style`, exact modal/popover pixel widths (`460px`, `344px`, `25px`), `touch-action` rules copied from `touch.css`, exact error/prompt wording, or hardcoded landing-demo script text.
- **One canonical owner per invariant:** Test math and validation once at the lowest layer (`domain`/`split`/`fx`), persistence and SQL races in `store`, HTTP status/authz/DTO contracts in `api`, and browser/mobile UX in `web/e2e`. Never duplicate full feature workflows across `store`, `api`, `e2e_test.go`, and Playwright.
- **Do not re-test shared UI primitives per screen:** `web/e2e/sheet.spec.ts` owns `Sheet.svelte`/`Modal.svelte` close, Back, Escape, drag, and dirty-guard mechanics, and `web/e2e/targets.spec.ts` (`360px`) owns `44px` tap-target and overflow checks. Do not repeat them across feature specs or across redundant viewports (`393px` + `360px`, or phone + desktop for viewport-independent store logic).
- **No PR-batch or one-off migration scatter files:** Add regression tests to the existing domain/feature test file (`itemized_test.go`, `ledger_model_test.go`, `security_hardening_test.go`, etc.) instead of creating `hardening_*`, `polish*`, or one-off historical migration test files.
- **Avoid real-time sleeps and redundant heavy setup:** Never add multi-second wall-clock waits in Playwright (e.g., 60s cooldowns) when backend Go tests already verify timing/limits.

## Living Docs Maintenance Rule

> **Update docs in the same change.** Whenever you modify the SQLite schema, HTTP routes/middleware, split or settlement math, security boundaries, design tokens, or UI conventions, update the corresponding `docs/*.md` file (and this index if needed) in the same commit/PR. If a doc disagrees with actual code, verify which is correct and fix the drift immediately.

## Issue Tracking (Kata)

This repo tracks work with `kata`:

```bash
kata list --agent              # View open issues and epics
kata claim <id>                # Claim an issue before starting work
kata close <id> --done         # Mark completed work
```

Active epics:
- `0c9e` — MVP: Receipt Club Go Web App & Agent API (closed)
- `0ja3` — Epic: Itemized Expenses, Receipt Scanning & Collaborative Allocation
- `yhgb` — Epic: Interactive Marketing Landing Page (live phone demo: Friday dinner, Tokyo trip, Night out)
- `9ypj` — Phase 2: Textable Receipt Agent, MCP/CLI & Future Quality-of-Life
