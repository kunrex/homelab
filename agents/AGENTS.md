# Agent Hub

- Read `.pi/artifacts/agent-hub-go-handoff.md` before changing domain contracts or routing semantics.
- Module: `github.com/kunrex/homelab/agents`; Go 1.26.
- All application source and tests belong under `src/`.
- `src/models/models.go`: domain/communication contracts, capability flags, and statuses.
  `src/models/api.go`: HTTP request/response bodies; controllers build explicit responses rather than serializing storage records.
- `src/runtime`: pure notification selection and concurrency-safe in-memory host/client/session registries; no HTTP or database dependencies.
- Host enrollment is intentionally unauthenticated name-only enrollment for a trusted deployment.
  Trim nonempty names; duplicate names create separate enrollments. Return a secret UUIDv4 credential once;
  the device stores and reuses it. The shared `devices` table persists only its SHA256 hash, name,
  internal enrollment UUID, creation time, kind (`host`/`client`), and capability bitmap.
  Hosts always have zero capabilities. Migration 2 preserves legacy host rows; Down refuses while clients exist.
- `src/auth`: validate opaque Bearer UUIDv4 credentials against Postgres on every authenticated request.
  Enforce the persisted host/client role on every request through shared bearer parsing and hashing.
  No JWTs, expiry, refresh, heartbeats, credential caching, or browser login implementation.
  Missing/invalid/unknown credentials are 401; database failures are generic 5xx. Never expose internal IDs/hashes
  in device APIs or log secrets; admin priority APIs deliberately use stable persistent device IDs.
- Public host IDs are runtime-only UUIDv4s allocated on the first authenticated activity report (even inactive)
  or session registration (initially inactive, preserving existing activity),
  stable across on/off reports within a hub run, and regenerated after restart. Activity is an explicit boolean,
  in memory only, with no automatic expiry. `Session.HostID` uses this public runtime identity.
- Client enrollment is also intentionally unauthenticated in this trusted deployment. Capabilities must be an
  explicit integer bitmap (0–7); undefined flags are rejected in the application and database. Capabilities
  describe presentation/delivery support, not authorization; changing them never changes a device's role.
- Public client IDs follow the same runtime-only rules as host IDs, allocated on first availability report
  (including false). Explicit client availability is memory-only, without expiry, session viewing, or heartbeat.
  Capability replacement persists the entire bitmap, including zero, without allocating a runtime ID or changing
  availability. Registries do not cache capabilities; each availability report uses its authenticated DB bitmap.
- tmux is the host's agent session environment, not a frontend client or notification destination.
- Pass notification preference explicitly; keep active views separate from availability.
- `src/env`: centralize environment access and optional local `.env` loading here.
  `godotenv.Load()` populates the process environment without overwriting existing values,
  including empty values. Pass typed configuration values
  to consumers; do not read environment variables elsewhere. Optional `ADMIN_TOKEN` is a separate opaque high-entropy
  Bearer token, not a UUID device credential. Empty/missing disables admin access (401); never log/expose tokens,
  including through dotenv parse errors. Admin middleware requires exactly one Authorization header and no body/query fallback.
- `src/persistance`: keep this spelling. Own all Postgres initialization here.
- `DATABASE_URL` is required by the config loader; `Init(databaseURL string)` opens and returns a `*pgxpool.Pool`
  using pgx/v5, pings with a five-second timeout, then applies pending migrations before serving. Close on failure;
  the caller owns `pool.Close()` on success. Keep connection/pool configuration and SQL queries in `src/persistance`.
  Goose uses a temporary `pgx/v5/stdlib.OpenDBFromPool(pool)` SQL adapter; closing it does not close the pool.
- `src/migrations`: embedded versioned Goose SQL with Up/Down; the runner only applies SQL to an existing database.
  Schema changes belong here, not inline initialization. Migration execution is separate from the ping timeout.
- `src/controllers`: all HTTP handlers (including health), JSON decoding/validation, status codes, and responses.
- `src/routes`: Chi wiring only; register controller functions/methods, not handler closures or response helpers.
- Route registration functions are called by `New(store, hosts, clients, sessions, adminToken)`; put purpose comments above declarations.
- `RegisterHost` registers only `POST /hosts/register` (201, credential only) and `POST /hosts/activity`
  (Bearer auth, required boolean `active`, 200 with runtime `id`, `name`, `active`). API responses/errors are JSON.
  Do not add list/admin/revoke endpoints or accept caller-supplied host identity.
- `RegisterClient` registers `POST /clients/register` (required name and capabilities; 201 credential only),
  `POST /clients/availability` (client Bearer, required boolean available; 200 id/name/capabilities/available),
  and `PATCH /clients/capabilities` (client Bearer, required bitmap; 200 capabilities only). Do not accept
  caller-supplied identity or kind. Host/client credentials on the other role's endpoints return 401.
- `RegisterSession` wires `POST /sessions/register` (host Bearer, trimmed nonempty agent; 201 explicit
  id/host_id/agent/state/summary/updated_at, initially idle/empty/server UTC) and `DELETE /sessions/{session_id}`
  (host Bearer; 204 once, invalid UUID 400, unknown/removed/wrong owner 404). Every registration gets a distinct
  UUIDv4. Runtime-only sessions privately retain persistent enrollment ownership; public host IDs cannot authorize
  removal or updates. `PATCH /sessions/{session_id}/state` accepts only working/completed/needs_input; stores
  working/idle/needs_input respectively and returns 200 with the full SessionResponse and fresh server UTC updated_at.
  Strict required string body rejects extra fields, trailing values, and bodies over 4 KiB (400); invalid UUID is 400,
  unknown/removed/wrong owner is 404. Updates preserve identity/summary and host activity. Repeated updates are allowed.
  Domain states retain idle/paused; needs_action is replaced by needs_input. The needs_input handler is a TODO no-op:
  state updates now, but outstanding requests/notification delivery and turn_completed events are not implemented.
  No session DB storage/migrations, expiry, activity-driven removal, list/event endpoints, or SSE yet.
  Authentication precedes validation; invalid/missing/client credentials are 401, DB authentication failures generic 503.
- Migration 3 creates `client_priorities` with exactly `id` (BIGINT identity PK), `priority` (unique nonnegative BIGINT),
  and `device_ref` (UUID FK devices, cascading delete). Deliberately NO unique constraint on `device_ref`.
  Backfill only clients ordered by created_at,id. Client enrollment appends exactly once at max(priority)+1 in the
  same transaction as device insertion; failure rolls back both. Hosts never receive slots. The FK cannot enforce kind;
  application insertion must. Never modify old migrations.
- All application priority mutations (enrollment append AND reorder) acquire the same `clientPrioritiesLock` transaction
  advisory lock before reading slots. Swap only `device_ref` with one UPDATE CASE; never rewrite slot IDs/priorities.
  Neighbors use less/greater priority ORDER BY LIMIT, tolerating gaps. Boundary moves succeed without changes.
- `RegisterAdmin` wires GET `/admin/clients` (200 `{clients:[{device_id,name,capabilities,priority}]}`, ascending priority),
  POST `/admin/clients/{device_id}/push_up` and `/push_down` (204 including boundaries). Admin middleware runs before
  handlers/DB work. IDs are persistent enrollment UUIDs, never runtime IDs. Invalid UUID=400, absent client/host=404,
  DB failure=503; errors are generic JSON. Do not expose hashes/credentials or runtime availability in admin lists.
- `GET /healthz` is liveness only; it must not query Postgres.
- `src/main.go`: load config, pass its DatabaseURL to Postgres Init, defer pool.Close(),
  construct the concrete shared device store and host/client/session runtime registries, construct routes, serve on :8080.
- Keep function signatures and conditions on single lines. Use gofmt tabs and aligned literals.
- Put a blank line before return statements preceded by other statements in the same block;
  sole-statement guard returns do not need a blank line.
- The hub communicates with existing agents; it does not orchestrate processes.
- Frontends own rendering; send semantic data, not UI markup or terminal escapes.
- Keep implementations concrete; add endpoints and authentication contracts only when requested.

Verified from the module root:
- `gofmt -w src`
- `go mod tidy`
- `go test ./...`
- `go test -race ./...`
- `go vet ./...`
- `go build -o /tmp/agent-hub-scaffold ./src`

Unit tests do not verify connectivity to a live Postgres instance. Opt-in integration tests use
`TEST_DATABASE_URL` via `env.TestDatabaseURL()` (no implicit `.env` loading), create a unique schema/search_path,
and drop only that schema during cleanup. Run `go test -v ./src/persistance -run Integration` to see skips/results.
Never start/install database services without authorization.
