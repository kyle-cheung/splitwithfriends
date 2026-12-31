# Receipt Club

Self-hosted group expense splitting built as a single Go binary with an embedded Svelte SPA and local SQLite (WAL mode). No external database, Redis, or third-party auth required.

## Highlights

- **Multi-currency & manual FX**: Exact integer minor units (`*_minor`), zero-decimal currencies (`VND`, `JPY`, `KRW`, `IDR`, `TWD`), and per-expense paid vs. settlement currencies.
- **Flexible splits & settlements**: Equal, exact, and percentage (basis-point) splits; one balance per person with simplified transfers (at most N-1); pay for a single expense or settle up overall, and undo any payment.
- **Placeholder seats & invite backfill**: Add friends before they sign up, share rotatable invite links, let them claim their seat (inheriting history and payout handle), or join as a new member with optional equal-expense backfill.
- **Agent-ready API**: Scoped `Bearer swf_...` tokens, `Idempotency-Key` replay safety, cross-group balance search, compact group digests, and an OpenAPI 3.1.0 schema at `/api/v1/openapi.json`.

## Local Development

### Prerequisites

- Go 1.25+
- Node.js 22+ (24+ recommended)

### Option 1: Hot-reload dev servers (two terminals)

```bash
# Terminal 1: Go API server (default http://localhost:8080)
make dev-api

# Terminal 2: Vite frontend dev server (proxies /api and /healthz)
make dev-web
```

### Option 2: Build and run as a single binary

```bash
cd web && npm install && npm run build
cd ..
go run ./cmd/server
```

Or build the static production binary directly:

```bash
make build
./bin/server
```

### CodeGraph (optional)

[CodeGraph](https://github.com/colbymchenry/codegraph) provides a local symbol and
call-relationship index for coding agents. Install the CLI once on each machine,
then initialize each checkout you want to index:

```bash
npm install -g @colbymchenry/codegraph@1.6.7
CODEGRAPH_TELEMETRY=0 codegraph init --yes --local-only
CODEGRAPH_TELEMETRY=0 codegraph status
```

The repository includes project-scoped MCP configuration for Codex
(`.codex/config.toml`) and Claude Code (`.mcp.json`). Restart your agent after
setup. Codex must trust this project to load its local configuration; Claude Code
may ask you to approve the project MCP server. Ensure `codegraph` is on the PATH
of the terminal or IDE launching the agent. No global agent configuration or
automatic prompt hooks are required.

```bash
# Works immediately in a terminal or a subagent without MCP access
CODEGRAPH_TELEMETRY=0 codegraph explore "ComputeGroupBalances CreateSettlement" --max-files 5

# Refresh before CLI queries after source edits; MCP watches while running
CODEGRAPH_TELEMETRY=0 codegraph sync
```

MCP usage has telemetry disabled. Use `CODEGRAPH_TELEMETRY=0` for CLI commands too.
The generated `.codegraph/` directory stays local and is excluded from Git and
Docker build contexts. Each developer builds their own index. Treat graph results
as navigation hints: caller lists can miss real calls, and frontend/backend
connections or framework behavior still require source inspection and tests.

### Environment Variables

| Variable | Default | Description |
| --- | --- | --- |
| `PORT` | `8080` | HTTP listen port (`0.0.0.0:$PORT`) |
| `DB_PATH` | `./data/split.db` | SQLite database file path (WAL mode) |
| `APP_ENV` | `development` | `development` or `production` |
| `BASE_URL` | `http://localhost:8080` | Public origin used to build shareable `/join/{token}` URLs |
| `SECURE_COOKIES` | `true` in `production`, else `false` | Sets the `Secure` flag on session cookies |
| `RESEND_API_KEY`, `EMAIL_FROM` | unset | Set both to require an emailed code (via Resend) at email signup |
| `TURNSTILE_SITE_KEY`, `TURNSTILE_SECRET_KEY` | unset | Set both, with the two above, to add a Cloudflare Turnstile bot check |

Setting only some of these turns email signup off. See [all variables](docs/architecture.md#railway-deployment--scaling-to-postgres).

## Deploying on Railway

The repository includes a multi-stage [`Dockerfile`](Dockerfile) and [`railway.toml`](railway.toml) (`healthcheckPath = "/healthz"`).

1. Create a new Railway project from this repository (Railway automatically picks up `railway.toml` and `Dockerfile`).
2. Attach a **Persistent Volume** mounted at `/data`.
3. Configure service environment variables:
   - `DB_PATH=/data/split.db`
   - `APP_ENV=production`
   - `BASE_URL=https://<your-app>.up.railway.app`
   - For a public site, the Resend and Turnstile variables above

   `RAILWAY_RUN_UID` is not needed: the container fixes volume ownership at startup, then runs the server as a non-root user.
4. Back up the SQLite file before deploying a version that adds `008_payment_per_expense.sql`: that migration is one-way.
5. Deploy. Railway verifies readiness via `GET /healthz` (`200 {"status":"ok"}` when SQLite responds, `503` otherwise).

## Agent API Quickstart

1. **Discover the schema** (public, no auth required):

   ```bash
   curl -s https://<your-host>/api/v1/openapi.json | jq '.paths | keys'
   ```

2. **Create a scoped Bearer token** in Settings (or via a logged-in browser session using `POST /api/v1/tokens`). Available scopes:
   - `read:groups` — read groups, members, and expenses
   - `read:balances` — read balances, settlements, `/api/v1/balances/search`, and `/api/v1/groups/{id}/digest`
   - `write:expenses` — create, edit, bulk-edit, delete, and restore expenses
   - `write:settlements` — record and void settlements
   - `manage:invites` — view and rotate group invite links
   - `manage:groups` — create/update/delete groups and manage members

3. **Query balances or a compact group digest**:

   ```bash
   export SWF_TOKEN="swf_..."
   export SWF_URL="http://localhost:8080"

   # Search who owes what across all your groups
   curl -s "$SWF_URL/api/v1/balances/search?member=Rob" \
     -H "Authorization: Bearer $SWF_TOKEN"

   # Compact summary of balances, recent activity, and unclaimed seats
   curl -s "$SWF_URL/api/v1/groups/<group_id>/digest" \
     -H "Authorization: Bearer $SWF_TOKEN"
   ```

4. **Safely retry writes with `Idempotency-Key`**:

   ```bash
   curl -s -i -X POST "$SWF_URL/api/v1/groups/<group_id>/expenses" \
     -H "Authorization: Bearer $SWF_TOKEN" \
     -H "Content-Type: application/json" \
     -H "Idempotency-Key: receipt-2026-04-05-pho" \
     -d '{
       "title": "Pho 24",
       "paid_currency": "VND",
       "paid_amount_minor": 400000,
       "split_type": "equal",
       "split_scope": "all_group"
     }'
   ```

   Replaying the same `Idempotency-Key` on the same endpoint returns the original response with `X-Idempotent-Replay: true` without creating duplicates. Reusing the key on a different endpoint returns `409 IDEMPOTENCY_CONFLICT`.

## Testing

```bash
CGO_ENABLED=0 go test -race -v ./internal/...
go vet ./internal/...
```
