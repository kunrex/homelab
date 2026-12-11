# Agent Hub — Go Handoff

Authoritative design incorporating approved Step 2: opaque host credentials and ephemeral runtime host IDs. Host enrollment/activity, persistence initialization, and pure notification selection are implemented; session interactions and frontend APIs below remain future work. This supersedes earlier persistent-public-host-ID, JWT, and host-heartbeat proposals.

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
    StateNeedsAction AgentState = "needs_action"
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

Host identity is separate from sessions: one host can run many sessions. A public host ID is a server-generated UUIDv4, allocated on the first authenticated activity report (including an inactive report). It remains stable across active/inactive reports within one hub run and is regenerated after hub restart. `Session.HostID` refers to this runtime ID, not the internal enrollment key. Names are labels, not authentication; duplicate names create separate enrollments.

Implemented endpoints:

- `POST /hosts/register {"name":"device name"}` → `201 {"credential":"<secret UUIDv4>"}`. Name is trimmed and must be nonempty. This is intentionally unauthenticated name-only enrollment for a trusted deployment; restrict network access accordingly. No persistent public host ID is returned. The secret is returned once; the host must store and reuse it, not enroll on every reconnect.
- `POST /hosts/activity {"active":true|false}` with `Authorization: Bearer <credential>` → `200 {"id":"<runtime UUIDv4>","name":"device name","active":true|false}`. `active` must be present and boolean; omitted/null is invalid. Identity comes from authentication, never a caller-supplied ID.

Active/inactive is explicit and held only in a concurrency-safe in-memory registry keyed by internal enrollment identity. No host heartbeats, TTL, automatic expiry, or inferred inactivity. A crashed/disconnected host can remain active until it explicitly reports inactive or the hub restarts. Host activity does not represent a live connection.

**tmux is the agent session environment attached to a host, not a frontend client or notification destination.** No tmux client implementation is planned here.

**Host liveness is not human presence.** A Mac may be running agents while locked or unattended.

A completed agent turn emits a `turn_completed` event and leaves the session `idle`. It does not mean the session ended or can no longer accept interaction.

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

Capabilities are a predefined bitmap, replacing the original struct/string-list proposal. Detailed flag semantics will be refined later.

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

- A client ID identifies a registered frontend, not just a frontend type. Separate installed notch instances have separate IDs. tmux is a host-side agent session environment, not a frontend.
- The hosted website is one registered web frontend. Its browser tabs/connections have distinct temporary connection IDs under that client; opening a tab does not create another notification-order entry. Browser authentication authorizes these connections; a public client ID does not authenticate them.
- Track web presence per connection. A client is available if any unexpired connection is available, and a session is actively viewed if any unexpired, available connection is presenting its live updates/questions. Closing one tab removes only its presence. The routing function below takes these active views separately from aggregated client availability.
- `CanNotify` means eligible for unsolicited notification delivery.
- `CanShowHistory` and `CanGiveAction` affect presentation/interaction, not notification preference. Fine-grained per-action support is deferred.
- The website may support history and actions without receiving unsolicited notifications.
- `Available` means eligible to reach the human now, not merely transport-connected. Adapters detect local conditions; the hub expires stale reports using server-assigned expiry.
- Viewing is scoped to a session. Watching A must not suppress B.
- An ntfy bridge can report usable delivery without claiming that the phone is currently being viewed.

A notification-only client still receives a semantic question and can present a summary plus a link to the website. It need not offer answer controls.

## 5. Notification order and routing

No `NotificationPolicy` type is needed for a single ordered list.

```go
// Ordered client instance IDs, highest preference first.
var notificationOrder []string
```

Persist the order, load it at startup, and synchronize access when runtime updates are implemented. Preference changes do not change presence, and presence changes do not rewrite preference.

Keep selection testable by passing the order explicitly:

```go
type NotificationOutcome string

const (
    NotificationSelected    NotificationOutcome = "selected"
    NotificationSuppressed  NotificationOutcome = "suppressed"
    NotificationUnavailable NotificationOutcome = "unavailable"
)

type NotificationSelection struct {
    Outcome  NotificationOutcome
    ClientID string // set only when selected
}

func SelectNotificationClient(
    sessionID string,
    order []string,
    clients map[string]Client,
    presence map[string]Presence, // aggregated client availability
    activeViews []Presence,      // individual connection reports
    now time.Time,
) NotificationSelection {
    for _, p := range activeViews {
        _, registered := clients[p.ClientID]
        if registered && p.Available && now.Before(p.ExpiresAt) &&
            p.ViewingSessionID == sessionID {
            return NotificationSelection{Outcome: NotificationSuppressed}
        }
    }

    for _, id := range order {
        c, exists := clients[id]
        p, reported := presence[id]
        if exists && reported && c.Capabilities.Has(CanNotify) &&
            p.Available && now.Before(p.ExpiresAt) {
            return NotificationSelection{
                Outcome: NotificationSelected,
                ClientID: id,
            }
        }
    }
    return NotificationSelection{Outcome: NotificationUnavailable}
}
```

This selects an attempted destination; it does not prove delivery. Failure fallback and unanswered-request escalation are separate concerns.

Active viewing suppresses redundant notifications for that session. `ViewingSessionID` may be reported only while the frontend is actually presenting live updates/questions to the human. A background browser tab, open SSH connection, or history-only view must not claim attention. `NotificationSuppressed` is distinct from `NotificationUnavailable`, so callers can distinguish intentional suppression from no reachable destination.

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

Postgres stores Step 2 enrollments through direct pgx/v5 queries on a `*pgxpool.Pool`. Connection initialization and SQL queries live under `src/persistance`; embedded, versioned Goose SQL lives under `src/migrations`. Startup creates the pool and pings with a five-second timeout, then applies pending migrations before serving (without imposing that ping timeout on migrations). The migration runner receives an open database and does not own connections. Persistence supplies a temporary `pgx/v5/stdlib.OpenDBFromPool(pool)` database/sql adapter and closes it after migration; closing this adapter does not close the caller-owned pool.

Migration `00001_create_host_enrollments.sql` records version 1 and preserves existing unversioned tables via `IF NOT EXISTS`. It includes Down SQL for rollback, but no rollback endpoint/CLI is provided:

```sql
CREATE TABLE IF NOT EXISTS host_enrollments (
    id UUID PRIMARY KEY,
    name TEXT NOT NULL,
    credential_hash BYTEA NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

`id` is an internal persistent enrollment key, never a public host ID. Store only the SHA256 hash of the high-entropy opaque UUIDv4 credential, never the raw secret. No slow password hashing is needed for this generated credential. Initialization closes the pgx pool on failure; `Init` returns `*pgxpool.Pool` on success and the caller defers `pool.Close()`. No revocation metadata or admin/list/revoke endpoints are included in Step 2.

Persist as frontend configuration is implemented:

- Frontend clients and capabilities.
- Notification order.

Persist as reliable interaction is implemented:

- Sessions and their host ownership, with persistent ownership/rebinding designed separately from ephemeral public `Session.HostID`.
- Outstanding requests and resolution state.
- Event/response IDs needed for deduplication.
- Delivery state if retry/fallback must survive restarts.

Keep runtime host IDs, explicit host activity, live connections, and current attention/presence ephemeral. After restart, hosts have no runtime entry until reporting again; no frontend is considered present until it reconnects/reports. Frontend presence expiry is separate from explicit host activity and is not implemented as host heartbeats.

Persisting requests does not by itself restore a dead agent process; an adapter must reconnect and confirm whether a session can still accept responses.

## 8. Authentication and hardened identity

### Host credential contract (approved Step 2)

IDs identify records; credentials prove entitlement. Never authenticate by hostname, IP, MAC address, or possession of a public runtime ID.

1. A device enrolls with a name in the trusted deployment. No enrollment authorization token is required in this approved scope.
2. The hub generates a secret UUIDv4 credential and a separate internal persistent enrollment UUID. Only the credential is returned, once.
3. The host stores the secret and reuses it across reconnects/restarts. PostgreSQL stores its SHA256 hash with the name and internal key.
4. Every activity request validates a single `Authorization: Bearer <credential>` header, hashes the exact token, and looks up the enrollment in PostgreSQL. There is no authentication cache or cookie fallback.
5. The authenticated internal identity selects the runtime registry entry. Neither internal keys nor credential hashes are serialized into public responses/errors.

Missing/malformed/unknown credentials return 401. Database lookup failures return generic 503; enrollment storage failures return generic 500. Domain endpoints return JSON. Names must be nonempty after trimming; malformed JSON and missing/null/non-boolean activity return 400. Duplicate names do not confer ownership or reuse credentials.

No JWTs, signing keys, credential expiry, refresh/renewal, host heartbeats, revocation field, or list/admin/revoke APIs are implemented. There is no credential-recovery endpoint: the host must retain its once-issued secret. Removing an enrollment through database operations invalidates the credential on its next request, but operational administration is outside this API scope.

TLS is required outside explicitly local development. Never put raw secrets in URLs, logs, or frontend JavaScript. Restrict access to the intentionally unauthenticated enrollment endpoint; this minimal contract is not hardened public self-service enrollment.

### Future frontend/browser authentication

Not implemented in Step 2. An agent adapter identity and human login are not interchangeable. A public client ID does not authenticate a frontend. Browser login and client binding need a separate concrete design; host bearer credentials do not authorize browser sessions.

Retain the future browser security requirements: Secure/HttpOnly cookies with appropriate SameSite if cookies are chosen, CSRF protection for cookie-authenticated mutations, browser WebSocket origin checks, and a defined WebSocket authentication handshake (browser APIs cannot set arbitrary Authorization headers). Long-lived connection authorization must be designed explicitly. Do not infer a JWT, expiry, heartbeat, or refresh implementation from these future requirements.

## 9. Runtime boundaries

`src/controllers` owns all HTTP handling, validation, and JSON responses; `src/routes` only wires controller methods/functions. HTTP bodies are defined in `src/models/api.go`, separate from domain/communication models and internal enrollment storage records.

```text
Agent adapter → authenticated session updates/events/requests → hub
Agent adapter ← validated responses for its sessions ← hub

Frontend → registration/presence/receipts/action responses → hub
Frontend ← session data/semantic deliveries ← hub

Hub → Postgres: internal enrollment identities and credential hashes now; frontend configuration and durable interaction state later
```

The hub owns authorization, request-to-session mapping, selection, deduplication, and single-resolution of requests. Agent adapters own integration with agent processes and acknowledge response receipt. Frontends own presence detection and rendering, including response delivery status. Single-resolution at the hub does not promise exactly-once effects in an agent runtime.

## 10. Initial verification goals

1. A host reuses its stored credential across reconnects; runtime ID is stable within a hub run and changes after restart. Duplicate names remain separate enrollments.
2. A host cannot report activity as another host; future session ownership must also derive from authentication.
3. Viewing session A suppresses A's redundant notifications, not B's.
4. Unavailable/expired notch falls through to ntfy; tmux is not a frontend destination.
5. Reordering preference changes selection without changing presence.
6. A notification-only client can receive a question it cannot answer.
7. A non-notifying web client can view and answer requests.
8. Responses reach the originating live session, not another session on the same host.
9. Concurrent responses cannot resolve one request twice; duplicate response IDs do not trigger another hub submission. Cancelled or already answered requests reject late responses.
10. Restart preserves enrollments/credential hashes but regenerates public host IDs and clears activity. Future persisted order/requests do not resurrect live presence.
11. Missing, malformed, and unknown opaque bearer credentials fail with 401. Each authenticated request checks Postgres; database failures return generic 5xx, not 401. Raw credentials and internal enrollment identities/hashes never appear in activity JSON or errors.
12. Failed notification delivery can try the next eligible destination without mutating preference.
13. Routing distinguishes selected, suppressed, and unavailable outcomes.
14. Two web tabs can report presence independently; closing one does not clear the other's active view, and neither creates a new preference entry.
15. Frontend response status distinguishes hub acceptance from adapter-confirmed delivery; missing confirmation is not shown as delivered.
16. A completed turn emits `turn_completed` and leaves the session idle.

## Change summary from the original proposal

- Implemented name-only trusted enrollment, persistent opaque credentials, and authenticated explicit host activity with ephemeral public IDs.
- Clarified that a reply is the human response to an offered action; named it `ActionResponse` in this handoff.
- Replaced capability fields/string lists with the three predefined bitmap flags.
- Replaced the `NotificationPolicy` wrapper with a notification-order slice.
- Added Postgres persistence boundaries and restart semantics.
- Replaced JWT access/renewal proposals with UUIDv4 host bearer secrets checked against stored SHA256 hashes on every request. Browser/client authentication remains future design.
- Defined `turn_completed` as an event with an idle resulting session state.
- Added explicit routing outcomes and a shared web frontend with per-connection presence.
- Added pending/answered/cancelled request lifecycle and frontend response-status feedback; crash-safe retries and exactly-once runtime effects remain outside v1.
- No host expiry, refresh, JWT, or heartbeat implementation. Future browser/client authentication, fine-grained flag semantics, durable session ownership across restart, and further transport reliability remain open.
