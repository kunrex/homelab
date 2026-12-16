# Agent Hub

- Read `.pi/artifacts/agent-hub-go-handoff.md` before changing domain contracts or routing semantics.
- Module: `github.com/kunrex/homelab/agents`; Go 1.26.
- All application source and tests belong under `src/`.
- `src/models/models.go`: domain/communication contracts, capability flags, and statuses.
  `src/models/api.go`: HTTP request/response bodies; controllers build explicit responses rather than serializing storage records.
- `src/runtime`: pure global client destinations selection and concurrency-safe in-memory host/client/session registries; no HTTP or database dependencies.
  `ClientDestinations` atomically publishes NotificationClientID + ActionClientID (public runtime IDs). Each role independently
  selects the first available AND SSE-connected client in persisted priority order with CanNotify / CanGiveAction respectively.
  CanShowHistory never grants notification/action eligibility; one client may fill both roles; empty IDs mean none.
  The same atomic snapshot includes copied ObserverClientIDs for ALL connected CanShowHistory clients, regardless
  of availability/priority. Replace and Current deep-copy the observer slice; latest selector failure clears it too. No session selection,
  active-view suppression, or expiry. Interaction delivery consumes this snapshot; presence remains a future model.
- `src/routing/session_views.go`: SessionViews builds explicit api.go SessionsSnapshot responses and broadcasts
  sessions_snapshot on the existing SSE stream to the current observers, with no DB work or locks held over Send.
  SessionRegistry.Snapshot atomically copies public sessions + uint64 revision; increments on successful Register,
  UpdateState/UpdateAttachedState (including repeated/completed), CreateRequest, and Unregister only.
  HostRegistry.NamesSnapshot copies runtime-ID->name; read sessions before names (EnsureHost precedes Register).
  Hosts with sessions only, sorted name/ID; sessions sorted ID; empty hosts is []. All six SessionResponse fields.
  Controllers publish after successful HTTP session mutations, subscription creation, and capability refresh;
  main installs AgentManager.SetSessionChangeHandler(views.Publish) for successful socket state/request mutations.
  Main installs selector.SetObserversAddedHandler(views.Publish): newly eligible observers get inventory when
  the latest successful refresh actually publishes them, even if subscribe/capability refresh was superseded.
  This callback runs outside BOTH publishMu and the DB gate (Send eviction can re-enter Refresh); no auth-time
  capability fallback. Only observer ID additions trigger it, not removals/reordering or role-only changes.
  First frame remains connected; initial snapshot is queued after Subscribe's lifecycle refresh. All histories
  get broadcasts, not just selected clients. Frontends replace inventory, ignore duplicate/older revisions, and
  reset revision on EVERY connected event (counter resets after restart). No GET /sessions, migrations, replay,
  deltas, heartbeat, turn_completed events, or changes to global notification/action semantics.
- `src/routing`: concrete ClientSelector orchestration joins persistent device IDs/capabilities/order to ClientRegistry.Snapshot
  and ClientManager.ConnectedClientIDs. Refresh serializes DB work through a context-aware gate; waiting plus DB work
  has a five-second timeout (or shorter caller deadline). Only the latest invocation may publish; its DB failure or
  timeout clears the pair, and obsolete results cannot overwrite it (obsolete calls return their own error or nil).
  Runtime registries cache no capabilities. Controllers refresh after enrollment, availability/capability changes, and admin
  reorder. Refresh failure returns generic 503 after the mutation was accepted (not rollback).
  Main installs selector.LifecycleChanged once with ClientManager.SetChangeHandler; lifecycle refresh uses a background
  context with Refresh enforcing the same total timeout. Hooks run AFTER transport locks on first subscription,
  last disconnect/eviction, and manager close.
  Multiple subscriptions retain eligibility until the last leaves; failed initial writes remove their subscription.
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
  (including false) or authenticated SSE attach (initially unavailable, preserving existing availability). Explicit client availability is memory-only, without expiry, session viewing, or heartbeat.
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
- Configuration requires nonempty `PGHOST`, `PGUSER`, `PGPASSWORD`, `PGDATABASE`; `PGPORT` defaults to 5432
  only when unset (numeric 1–65535), and `PGSSLMODE` defaults to require only when unset (disable, allow,
  prefer, require, verify-ca, verify-full). Prefer can fall back to plaintext; require does not guarantee server
  identity validation; recommend verify-full. Build the internal DatabaseURL safely with net/url and net.JoinHostPort;
  no legacy connection-URL input fallback. Never expose credentials in validation or dotenv errors.
- `Init(databaseURL string)` opens and returns a `*pgxpool.Pool` using pgx/v5 and pings with a five-second
  timeout, with NO migrations or DDL. Close on failure; the caller owns `pool.Close()` on success.
  `Setup(pool)` applies pending migrations using a temporary `pgx/v5/stdlib.OpenDBFromPool(pool)` SQL adapter;
  closing the adapter does not close the pool. Keep connection/pool configuration and SQL queries in `src/persistance`.
- `src/migrations`: embedded versioned Goose SQL with Up/Down; the runner only applies SQL to an existing database.
  Schema changes belong here, not inline initialization. Migration execution is separate from the ping timeout.
- `src/controllers`: all HTTP handlers (including health), HTTP JSON decoding/validation, status codes, and responses.
- `src/transports`: concrete AgentManager for WebSockets and distinct ClientManager for SSE (no generic transport registry).
  AgentManager owns the central session-ID connection map, WebSocket protocol parsing, and per-connection read/write pumps.
  Controllers authenticate, reserve the runtime lease, validate headers, and call websocket.Accept, then AgentManager.Adopt
  transfers connection/lease ownership on all outcomes (including rejection cleanup) and the handler returns.
  NewAgentManager(sessions) owns a background-derived context, never request.Context; Close cancels, closes sockets,
  releases leases, and waits for both pumps. It starts no goroutines without connections. Cleanup removes the map
  entry by identity before releasing the authoritative runtime lease. DELETE cancellation stops both pumps.
  One bounded 16-frame outbound queue orders protocol acks and AgentManager.Send(sessionID, message) text JSON.
  Send marshals immediately and reports enqueue only, not delivery; missing/closing connections, full queues, and
  closed managers return errors. Terminal frames atomically reject later sends; the writer drains earlier frames,
  sends the final ack, and closes 1000. Human responses use the same queue through exact-lease SendAttached.
  This separation enables independent future outbound replies, not HTTP concurrency (net/http already dispatches handlers concurrently).
  Verified coder/websocket v1.8.16 accept.go: Accept uses http.Hijacker and warns against request.Context afterward.
  net/http.Hijacker transfers connection lifetime to the caller; HTTP/1.x supports it, HTTP/2 does not.
  The current upgrade therefore requires HTTP/1.x; no HTTP/2 extended CONNECT support is claimed.
- ClientManager owns separate per-client SSE subscriptions, lifecycle, bounded 16-event queues, and semantic JSON
  encoding. Subscribe reserves a subscription; controllers defer subscription.Close and synchronously call Serve(ctx,w).
  Unlike hijacked WebSockets, SSE HTTP handlers MUST stay active for the entire stream. Close cancels subscriptions,
  rejects new subscriptions/sends, and waits for active Serve loops; pending subscriptions do not block shutdown.
  Each frame writes/flushes with a five-second write deadline (standard net/http; custom writers must support deadlines
  or Unwrap for bounded blocked-I/O shutdown). No writes after Serve returns. Never append JSON after streaming starts.
  Send(clientID,event,payload) marshals immediately, validates ASCII letters/digits/_/- event names, and broadcasts to
  every subscription for that client. Success means enqueue, not delivery. Missing subscriptions return ErrNotConnected;
  a full queue evicts/cancels only that subscription, continues healthy fanout, and returns ErrQueueFull (partial delivery).
  Subscription cleanup is identity-specific and never closes queue channels. No replay, event IDs, heartbeat, durable
  buffering, or generic HTTP send endpoint. Interaction events use Send; global destinations refresh through the optional lifecycle
  hook; attach/disconnect never changes availability/views.
- `src/routes`: Chi wiring only; register controller functions/methods, not handler closures or response helpers.
- Route registration functions are called by `New(store, hosts, clients, sessions, agents, frontends, selector, adminToken, broker, views)`; put purpose comments above declarations.
- `RegisterHost` registers only `POST /hosts/register` (201, credential only) and `POST /hosts/activity`
  (Bearer auth, required boolean `active`, 200 with runtime `id`, `name`, `active`). API responses/errors are JSON.
  Do not add list/admin/revoke endpoints or accept caller-supplied host identity.
- `RegisterClient` registers `POST /clients/register` (required name and capabilities; 201 credential only),
  `POST /clients/availability` (client Bearer, required boolean available; 200 id/name/capabilities/available),
  `PATCH /clients/capabilities` (client Bearer, required bitmap; 200 capabilities only), and GET `/clients/events`
  (same single-header DB-validated client Bearer; invalid/missing/host credentials 401, DB failure generic 503).
  Events respond as text/event-stream with Cache-Control:no-cache and X-Accel-Buffering:no, immediately flushing
  `event: connected` with JSON `{client_id:"<runtime-id>"}` and no SSE id. Identity comes only from authentication.
  Server/native frontends use bearer headers; browser login/cookies/CORS are not required or implemented. Do not accept
  caller-supplied identity or kind. Host/client credentials on the other role's endpoints return 401.
- `RegisterSession` wires `POST /sessions/register` (host Bearer, trimmed nonempty agent; 201 explicit
  id/host_id/agent/state/summary/updated_at, initially idle/empty/server UTC) and `DELETE /sessions/{session_id}`
  (host Bearer; 204 once, invalid UUID 400, unknown/removed/wrong owner 404). Every registration gets a distinct
  UUIDv4. Runtime-only sessions privately retain persistent enrollment ownership; public host IDs cannot authorize
  removal or updates. `PATCH /sessions/{session_id}/state` accepts only working/completed/needs_input; stores
  working/idle/needs_input respectively and returns 200 with the full SessionResponse and fresh server UTC updated_at.
  Strict required string body rejects extra fields, trailing values, and bodies over 4 KiB (400); invalid UUID is 400,
  unknown/removed/wrong owner is 404. Updates preserve identity/summary and host activity. Repeated updates are allowed.
  Domain states retain idle/paused; needs_action is replaced by needs_input. Standalone needs_input updates remain
  state-only for compatibility; only WS request creates interactions. turn_completed events are not implemented.
  No session DB storage/migrations, expiry, activity-driven removal, or session list HTTP endpoint.
  Current inventory is delivered only as sessions_snapshot on /clients/events to CanShowHistory observers.
  Authentication precedes validation; invalid/missing/client credentials are 401, DB authentication failures generic 503.
- `GET /sessions/{session_id}/ws` attaches one interaction-scoped agent socket to an existing session.
  Host Bearer authentication and atomic private ownership/reservation checks precede upgrade: 401 invalid/client,
  503 DB failure, 400 invalid UUID/bad upgrade, 404 unknown/foreign, 409 already attached; success is 101.
  `github.com/coder/websocket` retains default origin validation (non-browser agents may omit Origin).
  API frames live in `src/models/api.go`: text JSON only, one strict object, maximum 4 KiB per message.
  `{"id":"label","type":"state_update","state":"working"|"needs_input"}` permits repeated back-and-forth;
  `{"id":"label","type":"completed"}` must omit state. IDs are trimmed nonempty correlation labels, not UUIDs.
  Success sends `{"type":"ack","id":"label","session":SessionResponse}`. Invalid messages send generic
  `{"type":"error","id":"label if captured","error":"..."}` and continue without mutation (absent ID omitted).
  Binary closes 1003; oversize closes 1009. Explicit completed updates to idle, sends the final ack, then closes 1000.
  Disconnect/release never completes or unregisters; reconnect uses the same registered session. DELETE cancels
  its runtime lease and closes its socket; stale/idempotent releases cannot remove another attachment.
  Socket state mutations must use UpdateAttachedState through the authenticated identity with the connection's
  exact lease. Runtime checks ownership, attachment pointer equality, and uncancelled lease context under the
  same mutex as state/time mutation and lease release; retired readers must never overwrite a reconnect's state.
  Runtime leases have no HTTP/DB/network dependencies. PATCH remains independent of sockets.
  Question/response protocol is specified below. No turn_completed events, heartbeat, or automatic expiry.
- Runtime interactions: `src/runtime/interactions.go` extends SessionRegistry under its existing mutex. Requests have
  pending/answered/cancelled state; responses accepted/delivered/failed. Request creation and receipt validate private
  owner + exact active lease atomically. Deep-copy action params/payloads; validate typed reply_text/choose contracts.
  Multiple pending questions are allowed. Duplicate request correlation IDs within a session (including reconnects)
  are rejected with error, without mutation or redispatch; IDs remain reserved until hub restart.
- `src/interactions/broker.go` is the concrete coordinator, installed once via AgentManager.SetInteractionHandlers.
  It consumes destinations.Current, never selects or queries DB. A shared non-runtime mutex orders acceptance SSE
  before WS enqueue and delivered/failed SSE; never hold registry/transport locks during sends or lifecycle callbacks.
  Same nonempty action+notification destination gets ONE interaction_request `{request,notify:true}`; split roles get
  action interaction_request `{request,notify:false}` and notification `{session_id,request_id,prompt}`. Empty roles
  cause no sends; request ack is still successful/pending, not a delivery claim. No history broadcast/fallback/replay.
- New strict WS messages (existing text-only UTF-8/4 KiB rules and old messages/acks unchanged):
  `{"id":"correlation","type":"request","prompt":"Which?","actions":[{"id":"reply","kind":"reply_text","params":{}}]}`
  derives session ONLY from attachment, allocates hub UUID, sets needs_input, returns
  `{"type":"request_ack","id":"correlation","request_id":"UUID","session":SessionResponse}`.
  Actions require nonempty unique trimmed IDs. reply_text params omitted/{} only; choose params
  `{choices:[{id,label}]}` with nonempty unique trimmed choice IDs and nonempty trimmed labels; at least one action.
  Trim prompt/correlation ID; reject empty. Reject unknown fields by message type (including prompt/actions on old types).
- `POST /requests/{request_id}/responses`: client Bearer/DB validation BEFORE ID/body, current CanGiveAction required
  (403 otherwise), not restricted to selected/available clients. Strict 4 KiB `{action_id,payload}`; reply_text payload
  `{text:"nonempty"}` (whitespace-only rejected), choose `{choice_id:"offered ID"}`; reject unknown keys.
  Runtime resolves stored session, atomically accepts one answer and allocates response UUID; 202
  `{response_id,request_id,status:"accepted"}` on enqueue, 400 invalid input, 404 missing request, 409 answered/cancelled,
  401 auth failure, 503 DB/queue/disconnected. Enqueue failure returns `{error,response_id,request_id,status:"failed"}`:
  the answer stays terminal/answered (no reopen/retry); adapter must issue a NEW request. SSE failure never rejects an answer.
- `DELETE /requests/{request_id}` authenticates HOST Bearer before UUID parsing; owning enrollment of the
  still-registered session only (unknown/foreign/removed 404), no socket/lease required. Atomic pending->cancelled
  returns 204, repeated owner cancel 204, answered 409 (never undo acceptance); invalid UUID 400, auth 401/DB 503.
  No session state/time/revision mutation or snapshot. Broker serializes with answers/receipts and sends best-effort
  request_cancelled `{request_id,session_id}` only on change to deduplicated original attempted + current selected
  notification/action runtime clients. IDs-only dismissal is safe after capability removal; no broadcast/replay.
  This event covers explicit withdrawal only, not all lifecycle cancellation; adapter PATCHes next state itself.
- Agent receives `{"type":"action_response","response":ActionResponse}`. Receipt input
  `{"id":"correlation","type":"response_ack","response_id":"UUID"}` returns
  `{"type":"response_ack","id":"correlation","response_id":"UUID","status":"delivered"}`.
  Only first valid receipt sends response_status `{request_id,response_id,status:"delivered"}` to the exact submitting
  public runtime client ID (EnsureClient preserves availability), even after destination changes. Duplicate receipts
  are idempotent; foreign/retired lease/unknown/failed receipts error without effects. Receipt means adapter received,
  NOT agent runtime applied. Initial response_status accepted precedes WS enqueue; failures produce failed status.
- Completion (PATCH or WS) and DELETE atomically cancel pending questions and fail accepted/unacked responses;
  controllers/transport then flush best-effort failure statuses outside registry locks. Disconnect fails responses
  bound ONLY to the departing lease; unanswered requests survive reconnect. Late cleanup cannot fail new-lease responses.
  TakeFailures is an in-memory one-shot notification drain, not a replay log. All records last until restart; no DB
  interaction persistence/migrations, expiry/GC, GET request API, response replay, retries, fallback, or exactly-once claims.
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
- `src/main.go`: require exactly one command (`setup` or `run`) BEFORE config or database access.
  Load config, pass its derived DatabaseURL to Postgres Init, defer pool.Close(). `setup` calls Setup and exits
  without HTTP; `run` never migrates. Docker defaults to run; Kubernetes uses setup in an init container before run.
  For run, construct the concrete shared device store and host/client/session runtime registries, construct AgentManager(sessions)
  and ClientManager, defer both Close() after deferring pool.Close() so transports stop first, construct routes, serve on :8080.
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
