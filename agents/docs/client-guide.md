# Frontend / client integration guide

This guide is for a native frontend, notification bridge, or frontend **service**
that connects to the hub. It documents implemented APIs, not future browser login
or durable history features. For agent-side question creation and receipts, see the
[agent guide](agent-guide.md); for installation, see the [README](../README.md).

## Contents

- [Architecture and security](#architecture-and-security)
- [Identity and capabilities](#identity-and-capabilities)
- [Route catalog](#route-catalog)
- [Enrollment, availability, and capability replacement](#enrollment-availability-and-capability-replacement)
- [SSE connection and event reference](#sse-connection-and-event-reference)
- [Global destination selection](#global-destination-selection)
- [Submitting an answer and tracking status](#submitting-an-answer-and-tracking-status)
- [Priority administration](#priority-administration)
- [Minimal Node.js SSE client](#minimal-nodejs-sse-client)
- [Failure handling and integration checklist](#failure-handling-and-integration-checklist)
- [Implementation sources](#implementation-sources)

## Architecture and security

Frontends own rendering and human-availability detection. The hub sends semantic
JSON, not HTML, terminal escapes, UI layouts, or a browser application. A frontend
service authenticates with a persistent client Bearer secret, subscribes to SSE,
and posts human answers over HTTP. The hub routes answers to the originating
agent session; clients do not open the agent WebSocket themselves.

There is no implemented browser login, cookie authentication, CSRF flow, or CORS
middleware. Native browser `EventSource` cannot supply the required custom
Authorization header. Do not embed long-lived device credentials in public
browser JavaScript; use a securely designed frontend service/BFF and implement its
own browser security separately. Runtime client IDs do not authenticate users.

The application listens on plain HTTP port 8080. The supplied Tailscale Service
is `http://agents:8080`; local development can use `http://localhost:8080`.
Tailscale encrypts the network transport, not application HTTPS. There is no
direct TLS listener configuration. External exposure needs a secured TLS
terminator (`https://`, and `wss://` for agents), network restrictions, and a
separate enrollment access policy. Both enrollment routes are intentionally
unauthenticated in this trusted deployment; they are not hardened public signup.

Every authenticated HTTP request, including each new SSE connection, checks the
credential's exact SHA256 hash and persisted role in Postgres. Existing streams
are not reauthenticated for every event. There are no JWTs, auth caching, expiry,
refresh/recovery, revoke, or device-deletion APIs. Never place credentials/admin
tokens in URLs, logs, source control, or client-facing pages.

## Identity and capabilities

| Value | Lifetime | Meaning |
| --- | --- | --- |
| Client credential | Persistent enrollment | Secret canonical UUIDv4, returned once. Reuse securely across service/hub restarts. |
| Runtime client `id` / SSE `client_id` | Hub process | Public UUID; stable across availability toggles/multiple streams in that run, regenerated after restart. Not a credential. |
| Admin `device_id` | Persistent enrollment | Stable UUID exposed only by admin priority APIs; not the runtime client ID and not an authentication token. |
| Request `id` / `request_id` | Hub process | Hub-generated UUID for one question; use in response route. |
| Response `id` / `response_id` | Hub process | Hub-generated UUID for the accepted answer; correlate delivery statuses. |
| Action / choice IDs | Stored with request | Offered operation identifiers; submit exactly, not their display labels. |

Capabilities are an explicit integer bitmap, not a list of strings or booleans:

| Bit | Name | Current effect |
| --- | --- | --- |
| 1 | `CanNotify` | Eligible for global unsolicited notification selection. |
| 2 | `CanShowHistory` | Receives live `sessions_snapshot` inventory on SSE, regardless of availability; no durable history API. |
| 4 | `CanGiveAction` | Eligible for action selection; also required by response submission using the current DB value. |

Combine bits by addition/OR: 0 none, 1 notify, 2 history, 3 notify+history,
4 action, 5 notify+action, 6 history+action, 7 all. Only integers **0–7** are valid;
unknown bits, negative/fractional/string/null/omitted values are rejected. Zero
is valid. These self-declared capabilities are not trusted administrator-granted
roles or a public-access security boundary: a client can replace its own bitmap.
They never turn a host into a client or authorize admin operations or request cancellation.

## Route catalog

Authenticated client routes require exactly one `Authorization: Bearer <client
credential>` header. A missing/invalid/unknown/duplicate/host-role credential is
401; DB authentication failure is generic 503. Device tokens must be the exact
canonical lowercase UUIDv4 issued by enrollment. Authentication precedes ID/body
validation; answers additionally check capability 4 before ID/body validation.

JSON mutation bodies use defined fields, one value, maximum **4096 bytes**,
including trailing whitespace. Required values must be present and correctly
typed. Unknown fields, trailing values, and size violations return 400 (not 413).
Send `Content-Type: application/json`. Normal controller errors are JSON
`{"error":"..."}`; 204 has no body, health is plain text, SSE is a stream.

| Method and route | Auth | Body | Success | Other outcomes |
| --- | --- | --- | --- | --- |
| `GET /healthz` | None | None | 200 plain `ok\n` | Process liveness; does not query DB. |
| `POST /clients/register` | None, trusted network | `{name,capabilities}` | 201 `{credential}` | 400 validation; 500 enrollment storage; 503 post-enrollment selection refresh. |
| `POST /clients/availability` | Client | `{available}` boolean | 200 `{id,name,capabilities,available}` | 400 validation; 401 auth; 503 auth/selection refresh. |
| `PATCH /clients/capabilities` | Client | `{capabilities}` integer | 200 `{capabilities}` | 400 validation; 401 auth; 503 auth/update/selection refresh. |
| `GET /clients/events` | Client | None | 200 SSE | 401 auth; 503 auth/stream manager; 500 unsupported streaming writer, before streaming. |
| `POST /requests/{request_id}/responses` | Client + current bit 4 | `{action_id,payload}` | 202 `{request_id,response_id,status:"accepted"}` | 400 ID/body/action/payload; 401 auth; 403 capability; 404 unknown request; 409 answered/cancelled; 503 auth or terminal delivery failure. |
| `DELETE /requests/{request_id}` | Owning **host**, not client | Ignored | 204 pending → cancelled; repeated owner cancellation also 204 | 400 UUID; 401 invalid/missing/client auth; 404 unknown/foreign/removed session; 409 answered; 503 DB auth. |
| `GET /admin/clients` | Separate admin token | None | 200 `{clients:[...]}` | 401 auth/disabled; 503 DB. |
| `POST /admin/clients/{device_id}/push_up` | Admin | None needed | 204 | 400 UUID; 401 auth/disabled; 404 missing/host; 503 DB/selection refresh. |
| `POST /admin/clients/{device_id}/push_down` | Admin | None needed | 204 | Same as push_up. |

All host-side routes—`POST /hosts/register`, `POST /hosts/activity`,
`POST /sessions/register`, `PATCH /sessions/{session_id}/state`,
`DELETE /sessions/{session_id}`, and `GET /sessions/{session_id}/ws`—are covered
in the [agent route catalog](agent-guide.md#http-setup-and-route-catalog).
Client credentials cannot use host-authenticated routes.

The live session inventory is SSE-only. There is **no** GET session/request/history endpoint,
generic HTTP send/notification route, claim endpoint, notification read receipt,
client-authorized cancellation, destinations query, or device CRUD/revoke API. Domain
types such as Presence, Receipt, Delivery, and AgentEvent do not imply such routes.

## Enrollment, availability, and capability replacement

### Enroll once

```sh
export HUB_URL='http://agents:8080' # or http://localhost:8080
curl --fail-with-body -sS "$HUB_URL/clients/register" \
  -H 'Content-Type: application/json' \
  -d '{"name":"frontend-service","capabilities":5}'
# 201 {"credential":"<secret UUIDv4>"}; retain securely as CLIENT_CREDENTIAL.
```

Names are trimmed/nonempty; duplicate names create new enrollments and priority
entries, not an update. Successful enrollment returns only the credential with
`Cache-Control: no-store`. Reuse it; do not enroll on every startup/reconnect.
The persistent enrollment has a client role, bitmap, hashed credential, and an
appended priority slot, but initially no runtime availability or public ID.

**Mutation caveat:** client enrollment, availability, capability replacement,
and admin reorder refresh global selection after mutation. A refresh failure
returns `503 {"error":"client destinations unavailable"}` **after the underlying
mutation succeeded**, not a rollback; selection fails closed. In particular,
enrollment can persist but its credential never reach the caller. There is no
credential recovery/idempotency mechanism. Do not blindly retry enrollment or
relative priority moves after an uncertain response.

### Explicitly report human availability

```sh
curl --fail-with-body -sS "$HUB_URL/clients/availability" \
  -H "Authorization: Bearer $CLIENT_CREDENTIAL" \
  -H 'Content-Type: application/json' -d '{"available":true}'
```

200 example:

```json
{"id":"<runtime client UUID>","name":"frontend-service","capabilities":5,"available":true}
```

The first report allocates the ID even for `false`. An authenticated SSE attach
also allocates an ID if absent, initially **unavailable**, preserving any previous
report. Answer submission can also ensure the runtime identity after validation.
The ID stays the same regardless of which path first allocated it, until restart.

Availability can be reported before or after SSE connection, but selection needs
**both** availability and a stream. Connect/disconnect never implicitly sets it
true/false. It has no TTL, heartbeat, active-view or per-tab aggregation. Frontends
must explicitly report meaningful availability changes (focus/lock/local policy)
and can report false on shutdown. Opening one more stream or closing one of
several streams does not change the shared availability boolean.

### Replace the full capability bitmap

```sh
curl --fail-with-body -sS -X PATCH "$HUB_URL/clients/capabilities" \
  -H "Authorization: Bearer $CLIENT_CREDENTIAL" \
  -H 'Content-Type: application/json' -d '{"capabilities":4}'
# 200 {"capabilities":4}
```

This is replacement, not OR/merge; zero clears all bits. It persists without
allocating a runtime ID or changing availability, identity, or credential, and
refreshes the global destinations and inventory observer set. A connected client
gaining bit 2 receives a current snapshot; removing it stops future inventory sends.
Capabilities are read from DB, not cached
in runtime registries. A connected stream does not retain an old right to submit
answers: each response POST checks the then-current DB capability.

## SSE connection and event reference

```sh
curl --fail-with-body -N "$HUB_URL/clients/events" \
  -H "Authorization: Bearer $CLIENT_CREDENTIAL"
```

The 200 response has `Content-Type: text/event-stream`, `Cache-Control: no-cache`,
and `X-Accel-Buffering: no`. The first frame is immediately written/flushed:

```text
event: connected
data: {"client_id":"<runtime client UUID>"}

```

Subsequent frames have `event: <name>` and `data: <compact JSON>` followed by a
blank line. Parse SSE framing first, then JSON from `data`; network chunks are
not message boundaries. The following is the complete implemented event set.

### `connected`

`{"client_id":"<runtime client UUID>"}` is a handshake, not a replay snapshot or
availability acknowledgement. Every subscription receives its own first frame.

### `sessions_snapshot`

All connected clients with **bit 2**, including unavailable clients and every
subscription under their credential, receive the complete current session inventory.
It is independent of priority and the selected notification/action destinations.
An initial snapshot follows `connected`; successful session registration, state
updates (HTTP or WebSocket, including repeated updates and completion), question
creation (`needs_input`), and removal trigger fresh snapshots. Completion stores
`idle`, not `completed`. Disconnect alone does not remove or complete a session.

```json
{"revision":12,"hosts":[{"id":"<runtime host UUID>","name":"workstation","sessions":[{"id":"<session UUID>","host_id":"<runtime host UUID>","agent":"pi","state":"working","summary":"","updated_at":"<server UTC timestamp>"}]}]}
```

**Replace the entire displayed inventory**, not append events. Only hosts with
current sessions appear, grouped by runtime host ID (names need not be unique).
Hosts sort by name then ID; sessions sort by ID. Removing the last session yields
`{"revision":13,"hosts":[]}`. All lists are arrays, never null. Enrollment IDs,
credentials, host activity, questions, and answers are not part of this event.

`revision` is an unsigned 64-bit process-local counter, captured atomically with
the session list. Concurrent publications can arrive out of order or repeat.
Reset your cached revision **on every `connected` event**, accept the first
snapshot even at revision 0, then ignore revisions less than or equal to the last
applied revision. Revisions reset on hub restart; they are not SSE event IDs or
replay cursors. Use lossless integer parsing if your client needs the full uint64
range. Capability revocation stops future sends, not data already queued/in flight;
clear your own cached display when disabling history support.

### `notification`

```json
{"session_id":"<session UUID>","request_id":"<request UUID>","prompt":"Which environment?"}
```

Exactly these three fields: there are no actions, open URL, history record, or
receipt token. A notification-only client can render a summary; it cannot fetch
the full question by ID. If your own UI offers navigation, supply that navigation
in your frontend design, not an assumed hub route.

### `interaction_request`

```json
{"request":{"id":"<request UUID>","session_id":"<session UUID>","prompt":"Which environment?","actions":[{"id":"reply","kind":"reply_text","params":{}},{"id":"pick","kind":"choose","params":{"choices":[{"id":"dev","label":"Development"},{"id":"prod","label":"Production"}]}}]},"notify":false}
```

`request` has exactly `id,session_id,prompt,actions`. Render the offered semantic
actions. `notify:false` means present the question without an unsolicited alert;
`notify:true` means the same device also fills the notification role. Do not
assume receiving an action question always warrants a notification.

### `request_cancelled`

```json
{"request_id":"<request UUID>","session_id":"<session UUID>"}
```

Dismiss the question's action controls and notification by ID. Only explicit
host `DELETE /requests/{request_id}` withdrawal emits this event, for example
when a human answers in the local agent harness. It goes to original attempted
action/notification recipients plus the current selected action/notification
clients, once per runtime client. It is not a history broadcast or a universal
event for completion/session-removal cancellation. Original recipients may receive
this IDs-only dismissal even after their capability is removed; no prompt/action
parameters are included. Client credentials cannot cancel, even with bit 4.

Delivery is best effort with no replay or cancellation receipt. Duplicate owner
DELETE succeeds with 204 but does not resend the event. Withdrawal does not change
session state, `updated_at`, or revision and emits no `sessions_snapshot`; the
adapter reports its next state separately. Cancellation and answer acceptance
resolve atomically: if withdrawal wins, later HTTP answers return 409. If an answer
was already accepted (even if delivery failed), withdrawal returns 409 and never
undoes it. The owning host can safely retry DELETE after uncertain HTTP results;
unknown/foreign requests or removed sessions return 404.

### `response_status`

```json
{"request_id":"<request UUID>","response_id":"<response UUID>","status":"accepted"}
```

The same three-field shape carries `accepted`, `delivered`, or `failed`. It is
sent to the **exact submitting runtime client**, not necessarily either selected
destination. All of that client's active streams receive fanout. `accepted`
precedes the agent answer enqueue; `delivered` means adapter receipt, not runtime
application; `failed` is terminal delivery failure. No separate reason field is
included. HTTP and SSE can arrive in different observable order at your service.

### Stream lifetime and loss

Multiple subscriptions under one credential share a runtime identity and each
receives the client's broadcast events. Each has a bounded **16-event queue**;
a slow/full subscription is evicted independently while healthy ones continue.
Per-frame write/flush deadlines are five seconds; this is not an idle heartbeat.
Once streaming starts, failures end the stream rather than append JSON errors.

There are no SSE `id` fields, `retry` directives, heartbeat comments, durable
buffers, replay, or `Last-Event-ID` support. Reconnection is your client's job
and starts with a new `connected` event and a fresh inventory for bit 2, not old
questions/statuses. Use bounded
backoff and proxy settings appropriate for an idle long-lived stream. Keep parsing
fast; offload slow rendering/integration work. One stream remaining connected
retains selection eligibility when another disconnects.

`sessions_snapshot` is current state reconciliation, not historical replay or a
turn-completed notification. Bit 2 alone never receives interaction questions,
notifications, or answer statuses intended for other clients.

## Global destination selection

For each role independently, the hub chooses the first client in ascending
persisted priority that is explicitly **available AND SSE-connected** and has
bit 1 (notification) or bit 4 (action). Bit 2 is never an eligibility shortcut.
A single client may fill both roles; an empty role has no recipient. Selection
is global, not per session, and has no active-view suppression, expiry, or claim.

- Same notification/action device: **one** `interaction_request` with `notify:true`.
- Different devices: action gets `interaction_request` with `notify:false`;
  notification gets the three-field `notification` event.
- Missing role: nothing is sent for that role. A request can remain pending with
  no recipients and still be acknowledged successfully to its agent.

Delivery is attempted once using the current pair. No fallback, escalation,
question broadcast, or redispatch occurs when a frontend later connects or becomes
available. Selection refreshes after configuration/availability/reorder changes
and first attach/last disconnect; a failed latest refresh clears the pair. It
selects attempted destinations, not confirmed human attention or delivery.

Any action-capable client that knows the request may answer, even when **not
selected, unavailable, or SSE-disconnected**. Selection is not exclusive ownership.
However, no stream means delivery statuses can be missed; connect SSE before
answering if your UI needs live confirmation.

## Submitting an answer and tracking status

Use the hub UUID from `request.id`, an offered action ID, and its typed payload.
Do not send `client_id`, `session_id`, `response_id`, or an agent correlation label.
The hub resolves session ownership from the stored request and generates the
response UUID. It validates request/payload before ensuring a runtime client ID,
then revalidates atomically at acceptance to handle races.

```sh
curl --fail-with-body -sS "$HUB_URL/requests/$REQUEST_ID/responses" \
  -H "Authorization: Bearer $CLIENT_CREDENTIAL" \
  -H 'Content-Type: application/json' \
  -d '{"action_id":"reply","payload":{"text":"Proceed with development"}}'
# For the offered choose action instead:
# {"action_id":"pick","payload":{"choice_id":"dev"}}
```

`reply_text` accepts only `{text:<nonempty string>}`; whitespace-only text is
invalid, but nonempty text's leading/trailing whitespace is preserved. `choose`
accepts only `{choice_id:<offered ID>}`; labels are not IDs. Extra payload fields,
unknown actions/choices, missing/null fields, and wrong types are 400. Prompt,
action/choice IDs, and choice labels were normalized/trimmed when stored; submit
the offered IDs exactly (the response endpoint does not trim them for you).

Successful agent-queue enqueue returns 202:

```json
{"request_id":"<request UUID>","response_id":"<response UUID>","status":"accepted"}
```

Acceptance atomically changes pending → answered. Only one concurrent answer
wins. An initial accepted `response_status` is attempted **before** WebSocket
enqueue; the broker orders delivered/failed statuses after acceptance. SSE send
failure does not reject the answer. **202 is not delivery confirmation.** The
adapter receives `action_response` and sends a receipt; only then is delivered
attempted to the submitting client, even if destination selection changed.

Distinguish two important 503 shapes:

- Generic authentication/DB failure: `{"error":"client authentication unavailable"}`.
  There is no accepted response ID in that authentication failure.
- Terminal queue/disconnected delivery failure after acceptance:
  `{"error":"agent delivery unavailable","request_id":"<UUID>","response_id":"<UUID>","status":"failed"}`.
  Accepted and then failed SSE statuses are attempted as well. The request stays
  **answered**, even if the answer never entered the agent queue; no reopening.

An accepted answer can later fail on socket disconnect, completion, or session
removal before receipt. Delivery is bound to that socket lease: reconnect cannot
replay/acknowledge its old response. The adapter must deliberately issue a **new
request** for recovery. Do not automatically retry a failed/uncertain answer or
claim exactly-once runtime effects. A missing status after 202 is **unknown**, not
delivered; without replay or a GET endpoint there is no status reconciliation API.

Duplicate answers and late answers after completion/DELETE return 409 `request
no longer pending`. Removed sessions' cancelled request records remain in memory
until restart, so these are still 409, not 404. Unknown requests (including old
IDs after hub restart) return 404 `request not found`. Insufficient current
capability is 403 `client cannot give actions`, even if the caller knows the ID.

## Priority administration

Admin calls use the hub's optional **`ADMIN_TOKEN`**, a separate high-entropy
opaque Bearer secret; it need not be a UUID and is not a device credential.
Missing/empty server configuration disables all admin access with 401. Exactly
one Authorization header is required; no cookie, body, or query-token fallback.
Keep this token out of normal client deployments.

```sh
curl --fail-with-body -sS "$HUB_URL/admin/clients" \
  -H "Authorization: Bearer $ADMIN_TOKEN"
curl --fail-with-body -sS -X POST \
  "$HUB_URL/admin/clients/$DEVICE_ID/push_up" \
  -H "Authorization: Bearer $ADMIN_TOKEN"
curl --fail-with-body -sS -X POST \
  "$HUB_URL/admin/clients/$DEVICE_ID/push_down" \
  -H "Authorization: Bearer $ADMIN_TOKEN"
```

GET returns 200, ascending priority (smaller is preferred):

```json
{"clients":[{"device_id":"<persistent enrollment UUID>","name":"frontend-service","capabilities":5,"priority":0}]}
```

An empty result is `{"clients":[]}`. Lists include enrolled clients even with
capability zero or no runtime entry, but expose no credentials, hashes, slot IDs,
runtime client IDs, or availability. Use **device_id**, not SSE client_id, for
push operations. Invalid UUID → 400 `invalid device ID`; missing client or a host
ID → 404 `client not found`; DB failure → generic 503 `client priorities unavailable`.
Auth failure/disabled → 401 `invalid admin credential` before DB/ID validation.

Push calls need no body and return empty 204, including top/bottom boundary
no-ops. Each moves one occupied neighbor, tolerating priority gaps. Registrations
append; reordering swaps device references between fixed priority slots without
rewriting slot IDs/priorities. It changes selection, not availability. A refresh
503 can follow a successful move, so repeating a move is not safely idempotent.
There are no admin create/delete/revoke/rename/capability-edit endpoints.

## Minimal Node.js SSE client

Use Node 20+ and `npm install eventsource-parser@3` in your frontend project; save
as `.mjs`. Set `HUB_URL` and the cached `CLIENT_CREDENTIAL`. This sample explicitly
chooses an **always-available service** policy, reports true initially and false
on shutdown; real frontends should use actual human availability. It prints
questions without auto-answering; use the curl submission above or wire the
exported helper to a human-confirmed UI action. Notifications respect `notify`.

```js
import { createParser } from 'eventsource-parser';
import { setTimeout as delay } from 'node:timers/promises';
const base = (process.env.HUB_URL ?? 'http://localhost:8080').replace(/\/$/, '');
const credential = process.env.CLIENT_CREDENTIAL;
if (!credential) throw new Error('Set the cached CLIENT_CREDENTIAL');
const headers = { Authorization: `Bearer ${credential}` };
const stop = new AbortController();
for (const signal of ['SIGINT', 'SIGTERM']) {
  process.once(signal, () => stop.abort());
}
async function post(path, body, signal) {
  const res = await fetch(base + path, { method: 'POST', signal,
    headers: { ...headers, 'Content-Type': 'application/json' },
    body: JSON.stringify(body) });
  const value = await res.json();
  if (!res.ok) throw new Error(`${res.status}: ${JSON.stringify(value)}`);
  return value;
}
export async function submit(requestID, actionID, payload) {
  // No retry: a failure may already have terminally resolved the request.
  return post(`/requests/${requestID}/responses`,
    { action_id: actionID, payload }, AbortSignal.timeout(10000));
}
let inventoryRevision;
function onEvent(event) {
  const value = JSON.parse(event.data);
  if (event.event === 'notification') console.log('Notify:', value.prompt);
  if (event.event === 'interaction_request') {
    if (value.notify) console.log('Notify:', value.request.prompt);
    console.log('Render offered actions for human:', value.request);
  }
  if (event.event === 'request_cancelled') console.log('Dismiss question:', value.request_id);
  if (event.event === 'response_status') console.log('Answer status:', value);
  if (event.event === 'connected') {
    inventoryRevision = undefined; // Reset even when reconnecting to the same hub.
    console.log('Runtime client:', value.client_id);
  }
  if (event.event === 'sessions_snapshot' &&
      (inventoryRevision === undefined || value.revision > inventoryRevision)) {
    inventoryRevision = value.revision;
    console.log('Replace displayed hosts/sessions:', value.hosts);
  }
}
try {
  await post('/clients/availability', { available: true }, stop.signal);
  while (!stop.signal.aborted) {
    try {
      const res = await fetch(base + '/clients/events', {
        headers, signal: stop.signal,
      });
      if (!res.ok) {
        await res.body?.cancel();
        if (res.status === 401) throw new Error('Credential rejected; stop client');
        throw new Error(`SSE HTTP ${res.status}`);
      }
      const parser = createParser({ onEvent });
      const decoder = new TextDecoder();
      for await (const chunk of res.body) {
        parser.feed(decoder.decode(chunk, { stream: true }));
      }
      parser.feed(decoder.decode());
    } catch (err) {
      if (stop.signal.aborted) break;
      console.error(err.message);
      if (err.message === 'Credential rejected; stop client') break;
    }
    // Client-side reconnect delay only; no Last-Event-ID and no replay.
    await delay(3000, undefined, { signal: stop.signal }).catch(() => {});
  }
} finally {
  await post('/clients/availability', { available: false },
    AbortSignal.timeout(5000)).catch((err) => console.error(err.message));
}
```

## Failure handling and integration checklist

- Separate enrollment from ordinary startup. Store the issued secret securely;
  runtime IDs and admin device IDs are not credentials.
- Report availability explicitly. After hub restart it resets to false; the
  example's one-time initial report must be repeated by production restart
  recovery logic if a new `connected` runtime ID reveals a hub restart.
- Establish SSE before submitting answers. Track both UUIDs and handle accepted,
  delivered, failed, and unconfirmed outcomes. Multiple streams get duplicates
  by design; coordinate your frontend's UI work if sharing a credential.
- Treat `connected` as handshake only, not a list of pending questions. Persisting
  your own UI data does not make hub requests durable or reconstruct missing events.
- Bit 2 receives current inventory, not durable history or pending questions.
  Replace the list using revision ordering; reset the revision on every `connected`.
  Do not infer completion from stream loss or expect turn-completed events.
- Handle validation 400, role/auth 401, capability 403, unknown 404, terminal 409,
  and 500/503 separately. Never blindly retry an answer, enrollment, or priority
  move after an uncertain response. Safe recovery may need a new agent question.
- HTTP health success says nothing about DB availability or selected recipients.
  Persistent enrollment/capabilities/priorities survive restart; sessions,
  requests/responses, public IDs, availability, connections, and selection do not.

## Implementation sources

Routing: [all routes](../src/routes/routes.go), [client routes](../src/routes/client_routes.go),
[response route](../src/routes/request_routes.go), [admin routes](../src/routes/admin_routes.go).
HTTP: [clients/SSE](../src/controllers/clients.go), [responses](../src/controllers/responses.go),
[admin](../src/controllers/admin.go), [post-mutation refresh](../src/controllers/client_destinations.go),
[JSON decoder](../src/controllers/hosts.go), [health](../src/controllers/health.go).
Contracts/security: [wire types](../src/models/api.go), [models/flags](../src/models/models.go),
[device auth](../src/auth/host.go), [admin auth](../src/auth/admin.go).
Lifecycle: [SSE transport](../src/transports/clients.go), [client registry](../src/runtime/clients.go),
[interaction records](../src/runtime/interactions.go), [session cancellation](../src/runtime/sessions.go),
[broker](../src/interactions/broker.go), [pure selection](../src/runtime/client_destinations.go),
[selection refresh](../src/routing/client_destinations.go).
Persistence/configuration: [device store](../src/persistance/devices.go),
[priority slots](../src/persistance/priorities.go), [configuration](../src/env/env.go),
[listener/wiring](../src/main.go), [Tailscale Service](../service.yaml).
