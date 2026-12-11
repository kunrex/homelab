# Agent Hub — Go Handoff

Updated design incorporating the host, capability, persistence, and authentication discussion. **Design only; no application implementation yet.** This supersedes the original Go abstractions proposal.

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
    "context"
    "encoding/json"
    "time"
)

type Host struct {
    ID         string    `json:"id"` // hub-assigned
    Name       string    `json:"name"`
    LastSeenAt time.Time `json:"last_seen_at"`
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

Host identity is separate from sessions: one host can run many sessions. IDs are server-generated and stable; names are labels, not authentication.

Proposed hub operations, shown as signatures rather than implementations:

```go
func (h *Hub) RegisterHost(ctx context.Context, name string) (Host, error)
func (h *Hub) MarkHostActive(ctx context.Context) error
```

Registration requires authorized enrollment. Subsequent activity updates derive the host identity from the authenticated context, not a caller-supplied host ID. The server timestamps heartbeats. Active/inactive is derived from heartbeat age rather than a stored boolean.

A reconnect must reuse the enrolled identity rather than create a new host on every startup. The exact enrollment response/endpoint contract remains to be specified.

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

- A client ID identifies a registered frontend, not just a frontend type. Separate installed tmux/notch instances have separate IDs.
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

Postgres is the proposed database. Keep domain structs separate from credential-storage records; no ORM choice or full SQL schema is prescribed yet.

Persist initially:

- Hosts and credential bindings.
- Frontend clients and capabilities.
- Notification order.
- Credential issuance/revocation metadata.

Persist as reliable interaction is implemented:

- Sessions and their host ownership.
- Outstanding requests and resolution state.
- Event/response IDs needed for deduplication.
- Delivery state if retry/fallback must survive restarts.

Keep live connections and current attention/presence ephemeral initially. Stored `LastSeenAt` may remain useful, but after a restart no client is considered currently present until it reconnects/reports. Heartbeat history is not a live connection.

Persisting requests does not by itself restore a dead agent process; an adapter must reconnect and confirm whether a session can still accept responses.

## 8. Authentication and hardened identity

### Identity versus proof

IDs identify records. Credentials prove entitlement to those identities. Never authenticate a host/client by hostname, IP, MAC address, or possession of its public ID.

Controlled enrollment establishes identity:

1. An authorized user permits enrollment, proposed via a short-lived single-use enrollment token.
2. The hub assigns an ID and issues authentication material.
3. Installed adapters retain their identity/authentication material across reconnects.
4. Credentials can be revoked independently.

The exact enrollment/token-renewal API remains open.

### JWT decision

Use signed JWTs as a pragmatic, familiar authentication mechanism for v1, not to achieve stateless authentication. Credential revocation remains database-backed. JWTs are accepted through either:

```http
Authorization: Bearer <jwt>
```

or a browser cookie:

```http
Cookie: session=<jwt>
```

Adapters use bearer headers. Browser login sets a Secure, HttpOnly cookie with an appropriate SameSite setting; do not embed permanent adapter tokens in frontend JavaScript.

Suggested claims:

```json
{
  "iss": "agent-hub",
  "aud": "agent-hub",
  "sub": "credential-uuid",
  "iat": 1770000000,
  "exp": 1770003600
}
```

`sub` references a database credential record that binds authentication to a host, client, or browser login. IDs and times here are illustrative. Capabilities and notification preferences remain server-side because they can change independently of tokens.

The previous opaque-token/secret-hash proposal is superseded for access authentication by JWTs. Do not mechanically retain a `SecretHash` field unless we introduce a separate long-lived enrollment/refresh secret. JWT verification uses signing keys; the database record supplies identity binding and revocation.

### Validation and authorization

- Validate signature, a fixed allowed algorithm, issuer, audience, and expiration.
- Check that the credential record is active for immediate revocation; validation is deliberately database-backed, not purely stateless.
- Credential binding must be unambiguous. Exact browser-login/client association schema remains to be designed; an adapter identity and a human login are not interchangeable.
- Derive the acting identity from authentication. Hosts may update only their own sessions; clients may report presence only for their authorized identity.
- If an Authorization header is present, authenticate it. An invalid header must not silently fall back to cookies.
- Protect cookie-authenticated mutations against CSRF. Validate browser WebSocket origins as well.
- TLS is required outside explicitly local development. Do not put JWTs in URLs or logs.
- WebSocket authentication must follow a defined handshake; browser WebSocket APIs cannot simply set arbitrary Authorization headers. Same-origin cookies are suitable for the browser case. Long-lived connections must honor expiry/revocation, not just authenticate once forever.

### Still open: renewal

Unattended adapters need a way to continue authenticating after JWT expiry. Options discussed:

- A long-lived, revocable enrollment/refresh secret that obtains short-lived JWTs.
- Longer-lived JWTs with database-backed revocation initially.

No final choice or TTL has been made. Browser login, renewal, signing-key storage/rotation, and credential database schema require a concrete implementation design.

## 9. Runtime boundaries

```text
Agent adapter → authenticated session updates/events/requests → hub
Agent adapter ← validated responses for its sessions ← hub

Frontend → registration/presence/receipts/action responses → hub
Frontend ← session data/semantic deliveries ← hub

Hub → Postgres: identities, credentials, configuration, durable interaction state
```

The hub owns authorization, request-to-session mapping, selection, deduplication, and single-resolution of requests. Agent adapters own integration with agent processes and acknowledge response receipt. Frontends own presence detection and rendering, including response delivery status. Single-resolution at the hub does not promise exactly-once effects in an agent runtime.

## 10. Initial verification goals

1. One host can own multiple sessions and reconnect without duplicating its identity.
2. A host cannot heartbeat/update another host or its sessions.
3. Viewing session A suppresses A's redundant notifications, not B's.
4. Unavailable tmux falls through to notch; unavailable/expired notch falls through to ntfy.
5. Reordering preference changes selection without changing presence.
6. A notification-only client can receive a question it cannot answer.
7. A non-notifying web client can view and answer requests.
8. Responses reach the originating live session, not another session on the same host.
9. Concurrent responses cannot resolve one request twice; duplicate response IDs do not trigger another hub submission. Cancelled or already answered requests reject late responses.
10. Restart preserves registered identities/order/requests but does not resurrect live presence.
11. Revoked/expired/wrong-audience JWTs fail; invalid bearer headers never fall back to cookies.
12. Failed notification delivery can try the next eligible destination without mutating preference.
13. Routing distinguishes selected, suppressed, and unavailable outcomes.
14. Two web tabs can report presence independently; closing one does not clear the other's active view, and neither creates a new preference entry.
15. Frontend response status distinguishes hub acceptance from adapter-confirmed delivery; missing confirmation is not shown as delivered.
16. A completed turn emits `turn_completed` and leaves the session idle.

## Change summary from the original proposal

- Added server-assigned `Host` identity, enrollment, and authenticated heartbeats.
- Clarified that a reply is the human response to an offered action; named it `ActionResponse` in this handoff.
- Replaced capability fields/string lists with the three predefined bitmap flags.
- Replaced the `NotificationPolicy` wrapper with a notification-order slice.
- Added Postgres persistence boundaries and restart semantics.
- Selected JWT access authentication through bearer headers or browser cookies, with persistent credential bindings and revocation checks.
- Defined `turn_completed` as an event with an idle resulting session state.
- Added explicit routing outcomes and a shared web frontend with per-connection presence.
- Added pending/answered/cancelled request lifecycle and frontend response-status feedback; crash-safe retries and exactly-once runtime effects remain outside v1.
- Kept token renewal, exact schema, flag semantics, and further transport reliability as explicit unresolved details.
