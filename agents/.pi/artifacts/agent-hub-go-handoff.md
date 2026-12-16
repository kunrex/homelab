# Agent Hub — Go Handoff

Authoritative design incorporating approved host and client enrollment: shared persistent device credentials/roles, persistent client capability replacement, and ephemeral runtime host activity/client availability. These APIs, runtime-only session registration/unregistration and state updates, persistent client priority slots and token-protected priority administration, persistence initialization, and global independent notification/action destinations selection are implemented; interaction-scoped agent WebSocket state updates/completion and authenticated frontend SSE transport are also implemented. Runtime question payloads, frontend answers, and adapter receipt feedback are now implemented as described in the current interaction contract below. Live session inventory is now available through SSE as described below; browser login and connection-presence aggregation remain future work. Server/native SSE frontends use client Bearer headers; browser login is not a prerequisite. This supersedes earlier persistent-public-ID, JWT, and heartbeat proposals.

## Current implemented live session inventory (supersedes historical no-feed statements)

`CanShowHistory` (bit 2) subscribes ALL connected clients to `sessions_snapshot` on the existing
`GET /clients/events` stream, independently of explicit availability, priority, and global notification/action
selection (those roles are unchanged). First frame is still `connected`; a full current snapshot follows,
and successful registration, state updates (HTTP/WS, including repeated updates and completed->idle), WS
request creation (needs_input), and removal publish another full snapshot. Capability refresh updates observers
from current persisted values; newly enabled connected observers get a snapshot, revoked observers get no future sends.

Shape: `{revision:uint64,hosts:[{id:<runtime host ID>,name:<host name>,sessions:[SessionResponse]}]}`.
All six public session fields are present, no internal enrollment IDs. Only hosts with current sessions appear;
hosts sort by name then ID, sessions by ID, and empty hosts is `[]`. Frontends REPLACE the list, retain the highest
revision, ignore duplicates/older publications, and reset revision tracking on EVERY new `connected` event,
accepting the first snapshot even at revision zero. Revision is process-local and resets at restart.
Concurrent publications may reorder; this is not a historical event log or request replay.

SessionRegistry revision and copied sessions are captured under its existing mutex; increment on each successful
Register, UpdateState/UpdateAttachedState, CreateRequest, and Unregister, never invalid inputs or response receipt.
HostRegistry.NamesSnapshot is a pure copied runtime-ID/name map; read sessions first, then names because EnsureHost
precedes Register. `routing.SessionViews` maps explicit API objects, sorts, and sends to the copied observers from
ClientDestinations.Current without DB queries or locks held across Send/lifecycle callbacks. DestinationSnapshot
includes ObserverClientIDs, deep-copied on Current/Replace and atomically published/cleared with the role IDs by
the existing selector generation logic. AgentManager's separate SetSessionChangeHandler hook runs after successful
socket state/request mutations, outside transport/runtime locks; existing interaction Changed remains failure flushing.
Controllers publish after HTTP mutations, Subscribe (before Serve; connected is written before queued inventory),
and capability replacement refresh. Main also installs selector.SetObserversAddedHandler(views.Publish):
newly eligible observers receive current inventory when the latest successful refresh publishes their IDs,
even if the original subscribe/grant refresh was superseded. No authentication-time capability fallback.
Only observer-set additions notify, not failed/stale refreshes, removals, ordering, or role changes. The callback
runs outside both the publication mutex and DB serialization gate, since Send eviction may re-enter Refresh.
A new subscription or observer publication may cause harmless duplicate snapshots to other observers.

No new HTTP routes, GET /sessions, migrations, deltas, heartbeat, durable history/replay, or turn_completed event.
Disconnect alone neither completes nor unregisters. Existing bounded queue/eviction and fail-closed selector semantics
apply, and capability revocation cannot recall already queued/in-flight data. See docs/client-guide.md for integration.

## Current implemented interaction contract

This section supersedes the historical state-only/no-delivery statements below. Existing enrollment, state updates,
completion acks, SSE handshake, auth and global selection contracts are unchanged. All interaction data is runtime-only.

### Agent request and receipt wire protocol

Incoming text JSON remains strict by message type, one object, UTF-8, at most 4 KiB:

```json
{"id":"question-correlation","type":"request","prompt":"Which?","actions":[{"id":"reply","kind":"reply_text","params":{}},{"id":"pick","kind":"choose","params":{"choices":[{"id":"a","label":"A"}]}}]}
```

Session comes only from the authenticated attached socket, never a message field. Hub allocates the request UUID and
atomically validates exact lease/owner while storing it and setting session needs_input. Reply:

```json
{"type":"request_ack","id":"question-correlation","request_id":"<hub UUID>","session":{"id":"<session UUID>","host_id":"<runtime host UUID>","agent":"pi","state":"needs_input","summary":"","updated_at":"<server UTC timestamp>"}}
```

Prompt/correlation/action IDs and choice IDs/labels are trimmed and must be nonempty. At least one action is required;
action IDs and choice IDs within each choose action must be unique. Only reply_text (params omitted or `{}`) and choose
(nonempty `choices:[{id,label}]`) are supported. Kind-specific params reject extra fields, and stored RawMessages are
independent copies. Old state_update/completed types reject prompt/actions (even null); needs_input on state_update/PATCH
remains state-only. Duplicate request correlation IDs **within a session, including reconnects, always error** with no
mutation or repeat notification, even if payload matches. Multiple distinct pending requests are permitted.

Agent receives `{"type":"action_response","response":<models.ActionResponse>}`; response includes hub-generated
`id`, `request_id`, offered `action_id`, and validated `payload`. Agent receipt:

```json
{"id":"receipt-correlation","type":"response_ack","response_id":"<hub response UUID>"}
```

Reply: `{"type":"response_ack","id":"receipt-correlation","response_id":"<hub response UUID>","status":"delivered"}`.
Only an exact active owning lease may acknowledge its response. Unknown/foreign/stale/failed receipts error without
mutation. A delivered receipt is idempotent on that same lease, without a second frontend status event. Delivered means
adapter receipt, **not runtime application**. Existing completed still returns final idle ack and closes 1000.

### Selected semantic SSE delivery

The concrete `src/interactions.Broker` consumes `destinations.Current()`; it never selects destinations itself.

- Same nonempty action and notification client: one `interaction_request` with `{request:<models.Request>,notify:true}`.
- Distinct roles: action gets `interaction_request` with `{request,notify:false}`; notification gets `notification`
  with `{session_id,request_id,prompt}`. A role with no destination gets nothing.
- With neither destination, request stays pending and WS ack succeeds; no delivery is claimed.
- History capability alone causes no delivery. No retries, fallback, replay, broadcast, or GET request endpoint added.
  Notification-only links rely on the separately preselected action destination already receiving the full question.

### Frontend HTTP answers and status

`POST /requests/{request_id}/responses` requires one client Bearer header, authenticated against current DB role and
capabilities **before** parsing ID/body. Current CanGiveAction is required (403 without it); any enrolled action-capable
frontend may answer, not only the global selected one, and availability is not changed. Body is one strict object,
at most 4 KiB: `{action_id,payload}`. reply_text payload is `{text:"nonempty string"}` (whitespace-only invalid); choose
payload is `{choice_id:"offered ID"}`. Unknown keys, invalid action or payload → 400; unknown request → 404;
answered/cancelled request → 409; invalid auth → 401; DB auth failure → 503.

Hub resolves the stored session and atomically changes pending → answered, with one hub response UUID. Successful WS
enqueue returns **202** `{response_id,request_id,status:"accepted"}`. An initial `response_status` SSE with those fields
is attempted to the submitting runtime client **before** WS enqueue. A shared coordinator mutex prevents adapter receipt
from overtaking initial acceptance. SSE send failure does not reject an answer. Success means enqueue, not delivery.
WS enqueue failure returns **503** `{error,response_id,request_id,status:"failed"}` and attempts failed SSE. The request
remains terminal/answered: **no reopening or automatic retries**, including definitive prequeue failure. Adapter must
issue a new request after reconnect. This deliberately avoids ambiguous resubmission/double effects.

Only the first adapter receipt sends `response_status` `{request_id,response_id,status:"delivered"}` to the exact
submitting runtime client ID, even if global destinations change. Internal enrollment ownership is never exposed.
No SSE replay means a disconnected submitter can miss statuses; HTTP 202 is not delivery confirmation.

### Lifecycle and implementation boundaries

SessionRegistry's existing mutex owns sessions, leases, correlation registry, request lifecycle, and response records.
Completion (WS/PATCH) or DELETE cancels pending requests and fails accepted/unacked responses atomically. Disconnect
fails only accepted responses bound to the departing lease; unanswered requests survive reconnect. Delayed old-lease
cleanup cannot mutate new-lease responses. Registry methods never send or access DB. Controllers/transport callbacks
flush one-shot failed statuses outside runtime/transport locks; this is not a durable event/replay system.

`src/interactions/broker.go` is concrete orchestration over runtime, auth, AgentManager, ClientManager and destinations;
AgentManager installs typed Request/ResponseAck/Changed function callbacks to avoid import cycles. SendAttached binds
response enqueue to the originating lease. Broker serialization may include transport lifecycle selection refresh
(bounded to five seconds), but no registry/transport locks are held across that work. Routes.New now takes a final
broker argument, RegisterRequest wires the response controller, and main installs all shared dependencies once.

Remaining limitations: memory-only records retained until restart (no GC/expiry), no request GET/history query,
per-request explicit cancel endpoint, persistence/migration, response replay, retry/fallback, delivery timeout, durable
receipt recovery, browser auth, turn_completed events, or exactly-once runtime application. Unit tests exercise real
WS/SSE and broker submission without DB; full HTTP auth/answer integration is opt-in via TEST_DATABASE_URL.

## 1. Purpose and boundaries

A communication layer between a human and agents already running across hosts—not an agent orchestrator.

- Agent adapters report session state and interaction requests to a central hub.
- The hub routes semantic notifications using frontend preference and current presence.
- Each frontend renders its own UI; the hub never sends HTML, terminal escapes, or notch layouts.
- Replies return to the exact live session that originated the request.
- Notification destination and interaction destination may differ: learn about a question in the notch, answer on the website.

Go is the implementation language. Start with concrete data contracts and a pure routing function; do not introduce generic adapter/store/transport interfaces before actual implementations require them.

Assume one human user initially, multiple hosts, sessions, and frontend instances. OpenHub is reference material, not a chosen foundation.

## 2. Hosts and agent sessions

```go
package hub

import (
    "encoding/json"
    "time"
)

type Host struct {
    ID     string `json:"id"` // UUIDv4, runtime-only
    Name   string `json:"name"`
    Active bool   `json:"active"`
}

type AgentState string

const (
    StateWorking     AgentState = "working"
    StateIdle        AgentState = "idle"
    StatePaused      AgentState = "paused"
    StateNeedsInput  AgentState = "needs_input"
)

type Session struct {
    ID        string     `json:"id"`
    HostID    string     `json:"host_id"`
    Agent     string     `json:"agent"`
    State     AgentState `json:"state"`
    Summary   string     `json:"summary"`
    UpdatedAt time.Time  `json:"updated_at"`
}
```

Host identity is separate from sessions: one host can run many sessions. A public host ID is a server-generated UUIDv4, allocated on the first authenticated activity report (including an inactive report) or session registration. Registration creates an inactive host entry only if absent and preserves existing activity. It remains stable across active/inactive reports within one hub run and is regenerated after hub restart. `Session.HostID` refers to this runtime ID, not the internal enrollment key. Names are labels, not authentication; duplicate names create separate enrollments.

Implemented endpoints:

- `POST /hosts/register {"name":"device name"}` → `201 {"credential":"<secret UUIDv4>"}`. Name is trimmed and must be nonempty. This is intentionally unauthenticated name-only enrollment for a trusted deployment; restrict network access accordingly. No persistent public host ID is returned. The secret is returned once; the host must store and reuse it, not enroll on every reconnect.
- `POST /hosts/activity {"active":true|false}` with `Authorization: Bearer <credential>` → `200 {"id":"<runtime UUIDv4>","name":"device name","active":true|false}`. `active` must be present and boolean; omitted/null is invalid. Identity comes from authentication, never a caller-supplied ID.

- `POST /sessions/register {"agent":"pi"}` with host Bearer credential → `201 {"id":"<session UUIDv4>","host_id":"<runtime host UUIDv4>","agent":"pi","state":"idle","summary":"","updated_at":"<server UTC time>"}`. Agent is trimmed and nonempty; strict JSON decoding rejects unknown fields, multiple values, and bodies over 4 KiB. Every call creates a distinct session even for the same host/agent. Identity is derived only from the host credential.
- `DELETE /sessions/{session_id}` with host Bearer credential → 204 with no response body. No request body is required or parsed. Invalid UUID → 400; unknown, already removed, and another host's session all return the same 404. Authentication runs first: missing/invalid/unknown/client credentials → 401; database authentication failure → generic 503.

- `PATCH /sessions/{session_id}/state {"state":"working"|"completed"|"needs_input"}` with the owning host Bearer credential → 200 with the full six-field session response and fresh server UTC `updated_at`. Inputs map to stored `working`, `idle`, and `needs_input`, respectively; `completed` is an update, not a stored state. Repeated updates are allowed, with no transition graph. Only state/time change; identity, agent, summary, and host activity are preserved. Missing/null/non-string/unknown states (including `idle`, `paused`, and the old `needs_action`), extra fields, trailing JSON, and bodies over 4 KiB return 400. Invalid UUID → 400; unknown/removed/foreign sessions → 404. Authentication precedes ID/body validation with the same 401/503 rules as removal. The `needs_input` handler is an explicit TODO no-op: it updates state but creates no outstanding request or notification delivery.

- `GET /sessions/{session_id}/ws` with the owning host Bearer credential attaches an interaction-scoped agent WebSocket to an already registered session. Authentication precedes UUID validation and atomic ownership/reservation checks: invalid/client credentials → 401, DB failure → generic 503, invalid UUID/bad upgrade → 400, unknown/foreign → 404, duplicate attachment → 409; successful upgrade → 101. Default origin validation is enabled; non-browser agents normally omit Origin. Credentials belong only in the Authorization header, never URLs or subprotocols.

The implemented socket protocol is deliberately state-only. Each text message is exactly one strict JSON object, at most 4 KiB:

```json
{"id":"message-1","type":"state_update","state":"needs_input"}
{"id":"message-2","type":"state_update","state":"working"}
{"id":"message-3","type":"completed"}
```

`id` is a trimmed nonempty correlation label, not necessarily a UUID; it is echoed, not deduplicated. `state_update` accepts only `working` or `needs_input`, repeatedly in any order. `completed` must omit `state` entirely. Each success returns `{"type":"ack","id":"message-1","session":<full SessionResponse>}`. Explicit completion sets idle through the existing runtime update, sends its final idle snapshot ack, then closes normally (1000). These acks are not human-response delivery receipts or completion events. Invalid payloads/types/states/unknown fields return `{"type":"error","id":"label if captured","error":"invalid session message"}` (ID omitted if unavailable), leave state unchanged, and keep the loop open. Binary messages close with 1003; oversized messages close with 1009 without completing.

Exactly one socket may attach to a session. Runtime-only cancellable leases remain the authoritative exclusive reservation, with no HTTP/DB/network dependencies. The controller authenticates, parses the UUID, reserves, validates headers, and calls `websocket.Accept`, then hands the connection, authenticated identity, and lease to `src/transports.AgentManager.Adopt` and returns immediately. Adopt owns connection/lease cleanup even on rejection. The manager owns a central session-ID map and two pumps per connection: a reader for strict protocol validation and identity-owned, exact-lease-bound runtime updates, and a writer for all outbound application frames. Runtime validates the current attachment pointer and uncancelled lease context under the same mutex as state/time mutation and lease release, so a retired reader cannot overwrite a reconnect's state. This separates responsibilities and supports independent future replies; it is not needed to make HTTP handlers concurrent (`net/http` already does that).

`NewAgentManager(sessions)` derives its context from `context.Background`, never the HTTP request. `Close` cancels connections, closes sockets, releases leases, and waits for both pumps; it starts no background goroutines when idle. Main defers manager shutdown before pool shutdown (without adding an OS-signal framework). Cleanup removes only its own map entry before releasing the lease, so stale cleanup cannot erase a reconnect. The bounded 16-frame queue is shared by acks/errors and `AgentManager.Send(sessionID string, message any) error`. Send marshals JSON immediately and is nonblocking: success means **enqueued, not delivered**; unsupported JSON, missing/closing connections (`ErrNotConnected`), full queues (`ErrQueueFull`), and closed managers (`ErrClosed`) return errors. Duplicate adoption returns `ErrAlreadyConnected`. A terminal frame atomically rejects subsequent sends; earlier queued frames and the final ack drain before the writer closes normally. A full internal ack queue disconnects rather than blocking; an already-applied state update is not rolled back and delivery is not guaranteed. No human-response route or wire protocol has been added.

Handler detachment was verified against `github.com/coder/websocket` v1.8.16 `accept.go`: Accept calls `http.Hijacker.Hijack`, constructs its connection from the returned network stream, and explicitly warns against using request.Context afterward. `go doc net/http.Hijacker` confirms that the HTTP server no longer manages the hijacked connection, but cancels the request context when ServeHTTP returns. HTTP/1.x supports Hijacker; HTTP/2 intentionally does not, so this upgrade path does not support HTTP/2 extended CONNECT. Tests wait for handler return/request-context cancellation before exchanging frames. Normal or accidental disconnect releases only the attachment, never completes or unregisters the session; reconnect attaches to the same session without re-registration. DELETE cancels its attachment and closes the socket; PATCH remains independent. No heartbeat, inactivity timeout, or automatic completion is inferred. Question payloads, human-response delivery/receipts, notifications and turn-completed events are not implemented; `needs_input` remains a TODO no-op beyond state/time updates.

Sessions live only in a concurrency-safe in-memory registry, with private ownership keyed by persistent enrollment UUID and public `host_id` using the runtime host ID. No session storage/migration, expiration, session credential, or list endpoint is implemented. Explicit host inactivity does not remove sessions. Hub restart clears all sessions; further interaction/durable ownership design remains future work.

Active/inactive is explicit and held only in a concurrency-safe in-memory registry keyed by internal enrollment identity. No host heartbeats, TTL, automatic expiry, or inferred inactivity. A crashed/disconnected host can remain active until it explicitly reports inactive or the hub restarts. Host activity does not represent a live connection.

**tmux is the agent session environment attached to a host, not a frontend client or notification destination.** No tmux client implementation is planned here.

**Host liveness is not human presence.** A Mac may be running agents while locked or unattended.

A `completed` update currently leaves the session `idle` without emitting an event. A future completed-turn event pipeline will emit `turn_completed`; it is not implemented. It does not mean the session ended or can no longer accept interaction.

## 3. Requests, actions, and responses

```go
type Action struct {
    ID     string          `json:"id"`
    Kind   string          `json:"kind"`
    Params json.RawMessage `json:"params,omitempty"`
}

type Request struct {
    ID        string   `json:"id"`
    SessionID string   `json:"session_id"`
    Prompt    string   `json:"prompt"`
    Actions   []Action `json:"actions"`
}

type AgentEvent struct {
    ID        string    `json:"id"`
    SessionID string    `json:"session_id"`
    Kind      string    `json:"kind"`
    Summary   string    `json:"summary"`
    Request   *Request  `json:"request,omitempty"`
    CreatedAt time.Time `json:"created_at"`
}

// Previously called Reply; ActionResponse makes its purpose clearer.
type ActionResponse struct {
    ID        string          `json:"id"`
    RequestID string          `json:"request_id"`
    ActionID  string          `json:"action_id"`
    Payload   json.RawMessage `json:"payload"`
}
```

- `Session` is current state; `AgentEvent` records something that happened.
- `Request` identifies a concrete unresolved interaction.
- `Action` describes an operation the agent accepts for that request.
- `ActionResponse` is the human's selected action/input, submitted by a frontend and delivered back to the agent. It is not the agent's answer or a generic chat message.

Example agent request:

```json
{
  "id": "question-42",
  "session_id": "session-7",
  "prompt": "Which database should I use?",
  "actions": [{
    "id": "select-db",
    "kind": "choose",
    "params": {
      "choices": [
        {"id": "local", "label": "Local"},
        {"id": "staging", "label": "Staging"}
      ]
    }
  }]
}
```

Frontend response:

```json
{
  "id": "response-91",
  "request_id": "question-42",
  "action_id": "select-db",
  "payload": {"choice_id": "staging"}
}
```

The hub looks up the stored request to find the originating session. The agent adapter translates the response into that runtime's input mechanism.

Start with a small action vocabulary, such as `reply_text` and `choose`. Kind-specific parameters and responses must be validated; `json.RawMessage` does not replace validation. Choice IDs are stable identifiers, not display labels.

Track request lifecycle separately from the wire request: `pending`, `answered`, or `cancelled`. An agent can cancel an obsolete request; a session confirmed ended cancels its pending requests. A temporary disconnect alone does not establish that a session ended. Accepting an answer atomically changes a pending request to answered; reject late answers to answered or cancelled requests.

For v1, send response-status updates from the hub back to the submitting frontend: `accepted` means the hub accepted the answer, `delivered` means the adapter acknowledged receipt, and `failed` means delivery failed. Adapter receipt does not prove the agent runtime applied the input. If confirmation is lost, the frontend must not display delivery as confirmed. Crash-safe retries and exactly-once runtime effects are out of scope for v1.

New prompts, interruption, and resume commands are not modeled yet. Do not assume every adapter supports them.

## 4. Frontend capabilities, clients, and presence

Capabilities are a predefined bitmap, replacing the original struct/string-list proposal. Detailed flag semantics will be refined later. They describe presentation/delivery support, not authorization. The defined mask is 7 (notify=1, history=2, action=4); application and database validation reject undefined flags. Zero is valid.

Implemented client endpoints:

- `POST /clients/register {"name":"frontend name","capabilities":3}` → `201 {"credential":"<secret UUIDv4>"}`. Same trusted, unauthenticated enrollment and trimmed nonempty name rules as hosts; duplicate names create separate enrollments. Capabilities must be explicitly present as an integer. The route chooses `kind=client`; callers cannot supply kind or identity. Return only the credential, once, with `Cache-Control: no-store`.
- `POST /clients/availability {"available":true|false}` with client Bearer credential → `200 {"id":"<runtime UUIDv4>","name":"frontend name","capabilities":3,"available":true|false}`. Boolean is required (null/omitted invalid). Allocate the public ID on the first report, even false, or authenticated SSE attach (initially unavailable); retain across toggles/attaches within a run, regenerate after restart. Availability is explicit, memory-only, and never expires automatically.
- `PATCH /clients/capabilities {"capabilities":4}` with client Bearer credential → `200 {"capabilities":4}`. Replace the entire persistent bitmap, not OR flags. Zero removes all flags. This changes no credential, enrollment identity, creation time, public runtime ID, or availability, and does not allocate a runtime entry. The next availability report reads the current bitmap through authentication; the registry does not cache capabilities. An internal registry Snapshot returns copied runtime IDs/availability keyed by enrollment UUID; it contains no capabilities.

- `GET /clients/events` with the same single `Authorization: Bearer <client credential>` header → 200 `text/event-stream`, `Cache-Control: no-cache`, `X-Accel-Buffering: no`. Missing/invalid/unknown/host/duplicate credentials return generic JSON 401; DB failures return generic JSON 503. Caller-supplied IDs are never used. The initial flushed frame is `event: connected` with JSON `data: {"client_id":"<runtime UUIDv4>"}` followed by a blank line, with no SSE `id`. `Identity.EnsureClient` hides enrollment identity and preserves existing explicit availability; a new runtime client defaults to unavailable. Capabilities always come from authentication, never registry caches. Attach/disconnect do not alter availability or active views.

`src/transports.ClientManager` is a separate concrete subscription registry, not a generic abstraction shared with WebSockets. `Subscribe(clientID)` reserves an independent subscription; the controller defers its Close and synchronously calls `subscription.Serve(ctx,w)`. Unlike a hijacked WebSocket, the HTTP handler must remain active until Serve returns. The transport writes/flushed frames only while Serve runs; errors terminate the stream, never append HTTP JSON. `ClientManager.Close` cancels all subscriptions, rejects subscriptions/sends, and waits for active Serve loops (subscriptions that never started Serve do not block shutdown). Standard net/http per-frame write/flush deadlines bound blocked writes to five seconds; custom writers must implement deadline support or Unwrap for that bound. The deadline is cleared after each frame so idle HTTP/2 streams do not inherit a write timeout.

`ClientManager.Send(clientID string, event string, payload any) error` marshals semantic JSON once, validates event names as ASCII letters/digits/underscore/hyphen, and broadcasts `event: <name>\ndata: <compact JSON>\n\n` to every subscription of that client. It does no network I/O under the registry lock. Success means enqueued, not delivered. Each subscription has its own bounded 16-event queue; a full queue cancels/removes only that subscription, continues healthy fanout, and returns `ErrQueueFull` (partial fanout is possible). Missing subscriptions return `ErrNotConnected`, closed managers `ErrClosed`; invalid event names and unmarshalable payloads return errors without enqueue. Cleanup removes only its own subscription and never closes queue channels. No replay/event IDs, retry directives, durable buffering, heartbeat, HTTP send endpoint, agent-event wiring, or question/answer delivery is implemented. Global destination selection is integrated through lifecycle hooks, not delivery. `connected` is a handshake, not a replay event.

Host and client credentials are checked against Postgres on every authenticated request with persisted role enforcement. Cross-role use returns the same 401 as invalid credentials. All bodies use strict defined fields, one JSON value, and a 4 KiB limit. Malformed/missing capability or availability values return 400; database authentication/update failures return generic 503, enrollment failures generic 500.

The `Presence` model and connection/view/expiry design below are **future contracts, not selection inputs**, not fields in the enrollment table or implemented availability endpoints. No expiry, heartbeat, viewing-session, or browser-tab aggregation is implemented.

```go
type Capabilities uint32

const (
    CanNotify Capabilities = 1 << iota
    CanShowHistory
    CanGiveAction
)

func (c Capabilities) Has(flag Capabilities) bool {
    return c&flag == flag
}

type Client struct {
    ID           string       `json:"id"`
    Name         string       `json:"name"`
    Capabilities Capabilities `json:"capabilities"`
}

type Presence struct {
    ClientID         string    `json:"client_id"`
    Available        bool      `json:"available"`
    ViewingSessionID string    `json:"viewing_session_id,omitempty"` // actively presenting live updates/questions
    ExpiresAt        time.Time `json:"expires_at"`
}
```

- A public client ID identifies a frontend at runtime, not just a frontend type or its persistent enrollment key. Separate installed notch instances have separate IDs; IDs reset after hub restart. tmux is a host-side agent session environment, not a frontend.
- The hosted website is one registered web frontend. Its browser tabs/connections have distinct temporary connection IDs under that client; opening a tab does not create another notification-order entry. The implemented server/native SSE connections use client Bearer headers; future browser authentication needs a separate design. A public client ID does not authenticate either.
- Track web presence per connection. A client is available if any unexpired connection is available, and a session is actively viewed if any unexpired, available connection is presenting its live updates/questions. Closing one tab removes only its presence. Current global selection does not consume views or connection-presence aggregation.
- `CanNotify` means eligible for unsolicited notification delivery.
- `CanShowHistory` and `CanGiveAction` affect presentation/interaction, not notification preference. Fine-grained per-action support is deferred.
- The website may support history and actions without receiving unsolicited notifications.
- `Available` means eligible to reach the human now, not merely transport-connected. Adapters detect local conditions. The implemented explicit availability never expires; server-assigned expiry applies only to the future connection-presence design.
- Viewing is scoped to a session. Watching A must not suppress B.
- An ntfy bridge can report usable delivery without claiming that the phone is currently being viewed.

A notification-only client still receives a semantic question and can present a summary plus a link to the website. It need not offer answer controls.

## 5. Notification order and routing

No `NotificationPolicy` type is needed for a single ordered list.

The database supplies the ordered stable device IDs; selection receives ordered candidates after joining to runtime public IDs. There is no mutable global order slice.

Persistent preference is implemented in `client_priorities`; lower priority means higher preference. Client enrollment atomically appends one slot at max(priority)+1 in the same transaction as enrollment. Hosts receive no slots. Reordering swaps only device references between fixed slots; slot IDs and priorities never change. Gaps are supported by nearest lower/greater priority queries. Enrollment and reorder both acquire the same fixed `pg_advisory_xact_lock` before reading slots, serializing mutations across hub processes. Failure rolls back the whole transaction. Preference changes do not change presence, and presence changes do not rewrite preference.

Admin API (implemented):

- Configure optional `ADMIN_TOKEN` through `env.Load()`; local `.env` loads without overriding process values, including explicit empty values. Missing/empty disables admin access (401). Use a separate high-entropy secret, not a device credential; it need not be a UUID. No token logging or token body/query authentication.
- Exactly one `Authorization: Bearer <ADMIN_TOKEN>` header is required. Scheme is case-insensitive, token comparison is constant-time and exact. No device DB authentication runs for admin. Invalid/missing/duplicate credentials return generic JSON 401 before handlers/DB work.
- `GET /admin/clients` → `200 {"clients":[{"device_id":"<persistent devices.id>","name":"notch","capabilities":3,"priority":0}]}` in ascending priority order; empty list is `[]`. No credentials, hashes, slot IDs, or runtime availability are exposed.
- `POST /admin/clients/{device_id}/push_up` and `/push_down` → 204 without a body, including successful top/bottom no-ops. Invalid UUID → 400; unknown device or host → 404; DB failure → generic 503. No request body is required.
- These routes deliberately use stable persistent device UUIDs, not public runtime IDs. Device APIs continue hiding enrollment IDs. The concrete `src/routing.ClientSelector` joins these stable IDs to copied runtime registry entries; capabilities always come from the DB.

### Implemented global selection

`src/runtime/client_destinations.go` owns pure ordered-candidate selection and concurrency-safe publication of one `DestinationSnapshot`: `NotificationClientID` and `ActionClientID`, both public runtime IDs. Each role independently takes the first explicitly available AND SSE-connected client with `CanNotify` or `CanGiveAction`. `CanShowHistory` never grants eligibility. A single device may fill both roles; absent destinations are empty strings. Selection is global, not per-session; no active-view suppression, expiry, delivery, or question/answer flow is implemented.

`src/routing` is the concrete orchestration package, importing persistence, runtime, and transports without putting database work in runtime or transport. `ClientSelector.Refresh(ctx)` serializes DB work through a context-aware gate, bounding waiting plus DB work to five seconds or a shorter caller deadline. A short publication mutex assigns invocation generations and allows only the latest invocation to publish; it is never held over DB I/O. Latest-attempt failure or timeout clears both destinations, including when timing out while waiting. Obsolete successes and failures cannot overwrite a newer result; obsolete calls return their own error, or nil on success. `ClientRegistry.Snapshot()` returns a copy keyed by enrollment UUID, containing runtime ID and availability only. `ClientManager.ConnectedClientIDs()` returns a copy of subscribed runtime IDs. DB query failure clears both destinations (fail closed).

Client/admin controllers refresh after enrollment, availability reports, capability replacement (including zero and devices without runtime entries), and priority moves. A refresh failure returns generic 503 **after the underlying mutation may already have succeeded**, not a rollback. Main creates the shared runtime destinations and concrete selector, and installs `selector.LifecycleChanged` with `SetChangeHandler` before serving. Lifecycle refresh uses a background context with Refresh enforcing the same five-second total timeout and logs only a generic failure message. Callbacks run after transport locks are released on first subscription, last disconnect, last slow-queue eviction, and manager close. A subscription counts as connected before first flush; failed initial writes remove it. Closing one of several subscriptions retains eligibility. Availability never changes on attach/disconnect. No new HTTP destinations endpoint exists. Agent/session routes will consume this snapshot later.

The obsolete `SelectNotificationClient` implementation and its session-view/expiry tests were removed; global candidate, concurrency, lifecycle, and database integration tests replace them. This snapshot selects attempted destinations, not confirmed delivery. Failure fallback and unanswered-request escalation remain separate future concerns. Session-view suppression is not implemented; any future attention policy must be explicitly designed separately from this global snapshot.

## 6. Delivery and receipts

```go
type Delivery struct {
    ID       string     `json:"id"`
    ClientID string     `json:"client_id"`
    Event    AgentEvent `json:"event"`
    OpenURL  string     `json:"open_url"`
}

type Receipt struct {
    DeliveryID string `json:"delivery_id"`
    Status     string `json:"status"` // delivered, seen, failed
}
```

`OpenURL` is a conversation navigation hint, not a UI template. It must not contain credentials.

Delivery, viewing, and answering are different facts. A successful ntfy submission does not mean the human read it. A request being answered is tracked independently of notification receipts.

## 7. Persistence

Postgres stores shared host/client enrollments through the concrete `DeviceStore` using direct pgx/v5 queries on a `*pgxpool.Pool`. Connection initialization and SQL queries live under `src/persistance`; embedded, versioned Goose SQL lives under `src/migrations`. The binary requires exactly one `setup` or `run` command before reading configuration. Configuration requires PGHOST, PGUSER, PGPASSWORD, PGDATABASE, with unset-only defaults PGPORT=5432 and PGSSLMODE=require; src/env safely derives the internal connection URL. `Init` creates the pool and pings with a five-second timeout without DDL. Only `setup` invokes `persistance.Setup(pool)` to apply pending embedded SQL migrations and then exits without HTTP (without imposing the ping timeout on migrations). `run` serves without automatic migrations or a schema-version check. Provision the external database separately. Kubernetes runs setup in an init container before run; Docker defaults to run. The migration runner receives an open database and does not own connections. Persistence supplies a temporary `pgx/v5/stdlib.OpenDBFromPool(pool)` database/sql adapter and closes it after migration; closing this adapter does not close the caller-owned pool.

Migration `00001_create_host_enrollments.sql` records version 1 and preserves existing unversioned tables via `IF NOT EXISTS`. It includes Down SQL for rollback, but no rollback endpoint/CLI is provided:

```sql
CREATE TABLE IF NOT EXISTS host_enrollments (
    id UUID PRIMARY KEY,
    name TEXT NOT NULL,
    credential_hash BYTEA NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

Migration `00002_devices.sql` renames `host_enrollments` to `devices`, preserving every existing ID, name, hash, and timestamp. It adds `kind TEXT NOT NULL DEFAULT 'host'` constrained to `host`/`client`, plus `capabilities INTEGER NOT NULL DEFAULT 0` constrained to the defined mask (0–7). Hosts must have zero capabilities. Fresh installations apply all migrations sequentially; migrations 1 and 2 remain unchanged. Down migration 2 refuses while client rows exist rather than silently deleting clients or converting them into hosts; with only hosts it drops the added fields and restores the old table name.

`id` is a persistent enrollment key, never a public runtime host or client ID; only authenticated admin APIs expose it as `device_id`. Store only the SHA256 hash of the high-entropy opaque UUIDv4 credential, never the raw secret. No slow password hashing is needed for this generated credential. Initialization closes the pgx pool on failure; `Init` returns `*pgxpool.Pool` on success and the caller defers `pool.Close()`. No revocation metadata or revoke endpoints are included.

Client enrollment configuration and capabilities are persisted now in `devices`; availability, session viewing, live connections, and runtime public IDs are not stored there.

Migration `00003_client_priorities.sql` creates exactly three columns:

```sql
id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
priority BIGINT NOT NULL UNIQUE CHECK (priority >= 0),
device_ref UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE
```

There is deliberately **no unique constraint on device_ref** (explicit design decision); a nonunique lookup index is included. Only client enrollment inserts slots through the application, exactly once. The FK cannot enforce client kind by itself. Backfill inserts only existing clients with `row_number() OVER (ORDER BY created_at, id) - 1`; no host rows. Down drops the table. Appends and swaps share the transaction advisory lock; swaps use a single UPDATE CASE on the two slot IDs. Deletion cascades slots and may leave gaps; remaining slots are not renumbered.

Persist as reliable interaction is implemented:

- Sessions and their host ownership, with persistent ownership/rebinding designed separately from ephemeral public `Session.HostID`.
- Outstanding requests and resolution state.
- Event/response IDs needed for deduplication.
- Delivery state if retry/fallback must survive restarts.

Keep runtime host/client IDs, explicit host activity/client availability, live connections, and current attention/presence ephemeral. After restart, devices have no runtime entry until reporting again, registering a session (hosts), or attaching SSE (clients). Future frontend connection-presence expiry is separate from the implemented explicit activity/availability; neither implemented registry has heartbeat or expiry.

Persisting requests does not by itself restore a dead agent process; an adapter must reconnect and confirm whether a session can still accept responses.

## 8. Authentication and hardened identity

### Shared device credential contract (hosts and clients)

IDs identify records; credentials prove entitlement. Never authenticate by hostname, IP, MAC address, or possession of a public runtime ID.

1. A device enrolls with a name in the trusted deployment. No enrollment authorization token is required in this approved scope.
2. The hub generates a secret UUIDv4 credential and a separate internal persistent enrollment UUID. Only the credential is returned, once.
3. The device stores the secret and reuses it across reconnects/restarts. PostgreSQL stores its SHA256 hash with the name, internal key, role, and capability bitmap.
4. Every authenticated request validates a single `Authorization: Bearer <credential>` header, hashes the exact token, and looks up the enrollment and required host/client role in PostgreSQL. There is no authentication cache or cookie fallback.
5. The authenticated internal identity selects the runtime registry entry. Neither enrollment keys nor credential hashes are serialized into device responses/errors; protected admin client lists explicitly expose stable enrollment keys, never hashes.

Missing/malformed/unknown credentials return 401. Database lookup failures return generic 503; enrollment storage failures return generic 500. Domain endpoints return JSON. Names must be nonempty after trimming; malformed JSON and missing/null/non-boolean activity return 400. Duplicate names do not confer ownership or reuse credentials.

No JWTs, signing keys, credential expiry, refresh/renewal, host heartbeats, revocation field, or revoke APIs are implemented. The separate configured admin token authorizes only client priority listing/reordering. There is no credential-recovery endpoint: the host must retain its once-issued secret. Removing an enrollment through database operations invalidates the credential on its next request, but enrollment deletion is outside this API scope.

TLS is required outside explicitly local development. Never put raw secrets in URLs, logs, or frontend JavaScript. Restrict access to the intentionally unauthenticated enrollment endpoint; this minimal contract is not hardened public self-service enrollment.

### Future frontend/browser authentication

Client device enrollment/Bearer authentication is implemented above; human browser login and connection binding are not. An agent adapter identity and human login are not interchangeable. A public client ID does not authenticate a frontend. Browser login and client binding need a separate concrete design; host bearer credentials do not authorize browser sessions.

Retain the future browser security requirements: Secure/HttpOnly cookies with appropriate SameSite if cookies are chosen, CSRF protection for cookie-authenticated mutations, browser WebSocket origin checks, and a defined WebSocket authentication handshake (browser APIs cannot set arbitrary Authorization headers). Long-lived connection authorization must be designed explicitly. Do not infer a JWT, expiry, heartbeat, or refresh implementation from these future requirements.

## 9. Runtime boundaries

`src/controllers` owns HTTP handling, validation, upgrade acceptance, and JSON responses; `src/routes` only wires controller methods/functions. `src/transports` owns concrete AgentManager and ClientManager implementations: adopted WebSocket lifetime, the session connection map, bounded outbound queues, read/write pumps, socket protocol validation/acks, and SSE subscriptions/encoding/blocking stream lifetimes. It imports auth/runtime/models, not controllers or routes. Routes.New takes store, hosts, clients, sessions, agents, frontends, selector, adminToken; main defers both manager Close calls before pool.Close. Wire bodies remain defined in `src/models/api.go`, separate from domain/communication models and internal enrollment storage records.

```text
Agent adapter → authenticated session updates/events/requests → hub
Agent adapter ← validated responses for its sessions ← hub

Frontend → registration/presence/receipts/action responses → hub
Frontend ← session data/semantic deliveries ← hub

Hub → Postgres: internal device identities, roles, credential hashes, client capabilities and priority slots now; durable interaction state later
```

The hub owns authorization, request-to-session mapping, selection, deduplication, and single-resolution of requests. Agent adapters own integration with agent processes and acknowledge response receipt. Frontends own presence detection and rendering, including response delivery status. Single-resolution at the hub does not promise exactly-once effects in an agent runtime.

## 10. Initial verification goals

1. A host reuses its stored credential across reconnects; runtime ID is stable within a hub run and changes after restart. Duplicate names remain separate enrollments.
2. A host cannot report activity as another host; session registration and removal also derive ownership from authentication.
3. Global notification/action destinations are selected independently, with no session viewing suppression.
4. Unavailable or SSE-disconnected clients are skipped; explicit availability has no expiry. tmux is not a frontend destination.
5. Reordering preference changes selection without changing presence.
6. A notification-only client can receive a question it cannot answer.
7. A non-notifying web client can view and answer requests.
8. Responses reach the originating live session, not another session on the same host.
9. Concurrent responses cannot resolve one request twice; duplicate response IDs do not trigger another hub submission. Cancelled or already answered requests reject late responses.
10. Restart preserves enrollments/credential hashes but regenerates public host IDs and clears activity. Persisted order and future persisted requests do not resurrect live presence.
11. Missing, malformed, and unknown opaque bearer credentials fail with 401. Each authenticated request checks Postgres; database failures return generic 5xx, not 401. Raw credentials and internal enrollment identities/hashes never appear in activity JSON or errors.
12. Failed notification delivery can try the next eligible destination without mutating preference.
13. Global routing publishes one atomic pair of runtime IDs; an empty role means no eligible destination.
14. Two web tabs can report presence independently; closing one does not clear the other's active view, and neither creates a new preference entry.
15. Frontend response status distinguishes hub acceptance from adapter-confirmed delivery; missing confirmation is not shown as delivered.
16. A completed update leaves the session idle; future `turn_completed` event emission is not implemented.

## Change summary from the original proposal

- Implemented trusted host/client enrollment, shared persistent opaque credentials and role checks, persistent client capability replacement, explicit host activity/client availability, and ephemeral public IDs.
- Clarified that a reply is the human response to an offered action; named it `ActionResponse` in this handoff.
- Replaced capability fields/string lists with the three predefined bitmap flags.
- Replaced the `NotificationPolicy` wrapper with a notification-order slice.
- Added Postgres persistence boundaries and restart semantics.
- Replaced JWT access/renewal proposals with UUIDv4 host bearer secrets checked against stored SHA256 hashes on every request. Client device Bearer authentication is implemented; browser login remains future design.
- Implemented working/completed/needs_input updates, with completed stored as idle and needs_input delivery a TODO no-op. Defined future `turn_completed` event emission, not implemented yet.
- Added explicit routing outcomes and a shared web frontend with per-connection presence.
- Added pending/answered/cancelled request lifecycle and frontend response-status feedback; crash-safe retries and exactly-once runtime effects remain outside v1.
- No host expiry, refresh, JWT, or heartbeat implementation. Future browser login/connection binding, fine-grained flag semantics, durable session ownership across restart, and further transport reliability remain open.
