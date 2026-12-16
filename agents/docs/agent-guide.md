# Agent adapter integration guide

This guide describes the implemented hub protocol, not a proposed agent SDK.
The hub communicates with agents that already exist; it does not launch, supervise,
or orchestrate model processes. For the human-facing side, see the
[client guide](client-guide.md). Deployment remains in the [README](../README.md).

## Contents

- [Architecture and trust](#architecture-and-trust)
- [Credentials and identifiers](#credentials-and-identifiers)
- [HTTP setup and route catalog](#http-setup-and-route-catalog)
- [WebSocket protocol](#websocket-protocol)
- [Questions, actions, and notification routing](#questions-actions-and-notification-routing)
- [Answer receipt and completion](#answer-receipt-and-completion)
- [Disconnects, restart, and recovery](#disconnects-restart-and-recovery)
- [Minimal Node.js adapter](#minimal-nodejs-adapter)
- [Errors and implementation sources](#errors-and-implementation-sources)

## Architecture and trust

An **adapter** translates agent-runtime events into HTTP/WebSocket messages and
translates human answers back into the runtime's input mechanism. The model
itself need not know any hub credentials or networking details. A host can own
many independently registered sessions. tmux is a host-side agent session
environment, **not** a frontend client or notification destination.

```text
agent runtime <-> adapter -- host-authenticated HTTP + WebSocket --> hub
agent runtime <-> adapter <-- action_response -------------------- hub
human frontend <--------- semantic SSE notifications/questions --- hub
human frontend ---------- authenticated HTTP answer -------------> hub
```

Enrollment is intentionally unauthenticated and name-only. This is suitable only
for a trusted, access-restricted deployment, not public self-service enrollment.
Restrict network access to the hub, including enrollment routes. Duplicate names
create separate enrollments; names are labels, not credentials or deduplication keys.

The server listens on HTTP `:8080`; the supplied Tailscale Service exposes
`http://agents:8080`. Tailscale encrypts network transport but does not enable
application HTTPS. Local development can use `http://localhost:8080`. There is no
direct TLS listener configuration in the application. For external exposure, put
a properly secured TLS terminator in front and use `https://` and `wss://`.
Never send credentials over untrusted plaintext networks or put them in URLs,
logs, prompts, source control, or browser JavaScript.

## Credentials and identifiers

| Value | Issuer / lifetime | Purpose; not interchangeable |
| --- | --- | --- |
| Host credential | Hub; persisted enrollment, reusable across restarts | Secret canonical UUIDv4; authenticates host routes via Bearer header. Returned once; cache securely. |
| Internal enrollment ID | Hub/Postgres; persistent | Private ownership key, not returned by host APIs. |
| Runtime host `id` / session `host_id` | Hub; current process | Public identity, first allocated by activity report or session registration; never authentication. |
| Session `id` | Hub; current process | Public UUID identifying one registered session and its socket route. |
| Message `id` | Adapter | Trimmed, nonempty correlation label; need not be a UUID. Request labels are reserved per session. |
| Request `id` / `request_id` | Hub; current process | UUID for a recorded question, distinct from the adapter's correlation label. |
| Response `id` / `response_id` | Hub; current process | UUID for one accepted human answer; used for receipt acknowledgement. |
| Action / choice IDs | Adapter; stored with question | Stable, trimmed identifiers for offered operations/choices, not display labels. |

Postgres stores only the credential's SHA256 hash, along with enrollment metadata.
Every authenticated HTTP request (including the socket handshake) validates the
secret against the database and enforces the persisted host role. There are no
JWTs, refresh tokens, credential expiry, authentication cache, or credential
recovery/revoke APIs. Keep the exact issued lowercase canonical UUID string.
A public runtime UUID, even a valid UUIDv4, is not a usable credential.

## HTTP setup and route catalog

All authenticated calls require exactly one header:
`Authorization: Bearer <host credential>`. Missing, malformed, unknown, duplicate,
or client-role credentials return 401; DB authentication failures return generic
503. Authentication runs before session/request ID or body validation. Send JSON with
`Content-Type: application/json`: defined fields only, one value, at most 4096
bytes including trailing whitespace. Required values cannot be omitted/null.
Validation/size failures are 400, not 413. Bodies on DELETE are ignored.

| Method and route | Authentication | Success | Other route-specific outcomes |
| --- | --- | --- | --- |
| `GET /healthz` | None | 200 plain `ok\n` | Liveness only, no database readiness check. |
| `POST /hosts/register` | None, trusted network | 201 `{credential}` | 400 invalid name/body; 500 enrollment storage failure. |
| `POST /hosts/activity` | Host | 200 `{id,name,active}` | 400 invalid/missing boolean; 401/503 auth. |
| `POST /sessions/register` | Host | 201 full session below | 400 invalid/missing agent; 401/503 auth. |
| `PATCH /sessions/{session_id}/state` | Owning host | 200 full session | 400 invalid UUID/state/body; 404 absent/foreign; 401/503 auth. |
| `DELETE /sessions/{session_id}` | Owning host | 204, empty body | 400 invalid UUID; 404 absent/removed/foreign; 401/503 auth. |
| `DELETE /requests/{request_id}` | Owning host | 204, empty body (also repeated cancellation) | 400 invalid UUID; 404 unknown/foreign/removed session; 409 already answered; 401/503 auth. |
| `GET /sessions/{session_id}/ws` | Owning host | 101 upgrade | 400 invalid UUID/incomplete upgrade; 404 absent/foreign; 409 already attached; 401/503 auth; library upgrade checks also apply. |

Client enrollment, availability, capabilities, SSE, answer submission, and all
admin routes are documented in the [client route catalog](client-guide.md#route-catalog).
A host credential cannot answer frontend requests or subscribe to frontend SSE.
There is no generic notification POST, host list, HTTP session list, session GET,
or history query.

### 1. Enroll once, retain the credential

The following curl commands are examples to run deliberately against your hub;
they are not startup scripts. Supply secrets from secure local configuration.

```sh
export HUB_URL='http://agents:8080' # or http://localhost:8080
curl --fail-with-body -sS "$HUB_URL/hosts/register" \
  -H 'Content-Type: application/json' -d '{"name":"workstation"}'
# 201 {"credential":"<secret UUIDv4>"}; securely retain it as HOST_CREDENTIAL.
```

Successful enrollment has `Cache-Control: no-store`. Do not enroll on every boot,
session, or reconnect. A lost enrollment response can leave a persistent device
whose credential you do not possess; there is no idempotency key or recovery API.

### 2. Explicitly report activity when appropriate

```sh
curl --fail-with-body -sS "$HUB_URL/hosts/activity" \
  -H "Authorization: Bearer $HOST_CREDENTIAL" \
  -H 'Content-Type: application/json' -d '{"active":true}'
```

The full 200 response is `{"id":"<runtime-host UUID>","name":"workstation","active":true}`.
The first report allocates the ID even for `false`; subsequent reports preserve
it within the hub run. Activity is optional for session registration. It is an
explicit boolean, not human presence or a socket-connected indication. It has no
TTL, heartbeat, or automatic inactivity. Report `false` on an orderly host
shutdown if that reflects your policy; a crash can leave it true until restart.

### 3. Register a session

```sh
curl --fail-with-body -sS "$HUB_URL/sessions/register" \
  -H "Authorization: Bearer $HOST_CREDENTIAL" \
  -H 'Content-Type: application/json' -d '{"agent":"pi"}'
```

`agent` is trimmed and must be nonempty. Every call creates a distinct session:

```json
{"id":"<session UUID>","host_id":"<runtime-host UUID>","agent":"pi","state":"idle","summary":"","updated_at":"<server UTC timestamp>"}
```

These are the six fields returned by session registration, PATCH, and socket
session snapshots. Registration ensures a runtime host exists, initially inactive
if new; it **does not mark the host active** or overwrite an existing activity
report. Sessions and their private enrollment ownership are memory-only.

### 4. State updates and removal

```sh
curl --fail-with-body -sS -X PATCH "$HUB_URL/sessions/$SESSION_ID/state" \
  -H "Authorization: Bearer $HOST_CREDENTIAL" \
  -H 'Content-Type: application/json' -d '{"state":"working"}'
curl --fail-with-body -sS -X DELETE "$HUB_URL/sessions/$SESSION_ID" \
  -H "Authorization: Bearer $HOST_CREDENTIAL"
```

PATCH accepts exactly `working`, `needs_input`, or `completed`, storing respectively
`working`, `needs_input`, or **`idle`**. `completed` is an input operation, not a
stored state. `idle`, `paused`, and legacy `needs_action` are not accepted updates.
Repeated updates are allowed; identity, summary, and host activity stay unchanged,
and `updated_at` is fresh server UTC. Standalone `needs_input` creates **no question
or notification**. PATCH completion cancels outstanding interactions but **does
not close an attached WebSocket**. DELETE cancels questions/unacknowledged answers,
removes the session, and cancels its socket; a second DELETE is 404, not 204.

## WebSocket protocol

Connect to `ws://agents:8080/sessions/<session UUID>/ws` with the same host Bearer
header. A WebSocket library supplies the HTTP/1.x upgrade headers, version 13,
and key. The current server requires HTTP/1.x hijacking, not HTTP/2 extended
CONNECT. Default library origin checks remain enabled; native adapters normally
omit `Origin`. Exactly one live socket/lease may attach per session (409 otherwise).

For manual inspection, with `HUB_WS_URL` set to `ws://agents:8080`:

```sh
npx wscat -c "$HUB_WS_URL/sessions/$SESSION_ID/ws" \
  -H "Authorization: Bearer $HOST_CREDENTIAL"
```

Each message is one strict **UTF-8 text JSON** object, at most 4 KiB. Fields are
allowed by message type, not merely by the combined schema. Omit irrelevant
fields entirely, even if null. There is no message type named `needs_input`.

| Adapter → hub type | Exact fields beyond `id,type` | Successful hub reply |
| --- | --- | --- |
| `state_update` | `state`: `working` or `needs_input` | `ack` with `id,session` |
| `request` | `prompt,actions` | `request_ack` with `id,request_id,session` |
| `response_ack` | `response_id` from received answer | `response_ack` with `id,response_id,status:"delivered"` |
| `completed` | None; omit `state` | Final `ack` with idle session, then close 1000 |

```json
{"id":"work-1","type":"state_update","state":"working"}
{"type":"ack","id":"work-1","session":{"id":"<session UUID>","host_id":"<host UUID>","agent":"pi","state":"working","summary":"","updated_at":"<UTC timestamp>"}}
```

All correlation labels are trimmed/nonempty and echoed. State update labels are
not deduplication keys. **Request labels are reserved per session**, including
across reconnects; resending the same label is rejected even with identical
content and even after its question is answered. Use a fresh label for a genuinely
new question. Multiple questions with distinct labels may be pending concurrently.

## Questions, actions, and notification routing

To actually ask for human input, send:

```json
{"id":"question-1","type":"request","prompt":"What should I do next?","actions":[{"id":"reply","kind":"reply_text","params":{}},{"id":"pick","kind":"choose","params":{"choices":[{"id":"continue","label":"Continue"},{"id":"stop","label":"Stop"}]}}]}
```

The session is derived solely from the authenticated attachment. Do not send
`session_id`, host/client IDs, or a caller-generated request UUID. The hub stores
a pending request, allocates its UUID, sets the session to `needs_input`, attempts
SSE delivery, and returns:

```json
{"type":"request_ack","id":"question-1","request_id":"<hub request UUID>","session":{"id":"<session UUID>","host_id":"<host UUID>","agent":"pi","state":"needs_input","summary":"","updated_at":"<UTC timestamp>"}}
```

Validation is typed, not arbitrary JSON:

- Prompt and correlation label are trimmed and must be nonempty.
- At least one action is required. Action IDs are trimmed, nonempty, unique.
- `reply_text` accepts omitted `params` or `{}` only (not null or extra keys).
  The hub normalizes stored params to `{}`. Human payload is `{"text":"answer"}`.
- `choose` requires `params:{"choices":[{"id":"a","label":"A"}]}` with at least
  one choice. IDs/labels are trimmed/nonempty; choice IDs must be unique within
  that action. Human payload is `{"choice_id":"a"}`, using the offered ID exactly.
- No other action kinds or params/payload fields are accepted. Text must contain
  non-whitespace, but valid text's leading/trailing whitespace is **preserved**.

Agents do not choose frontend recipients. The hub's global selection independently
chooses the highest-priority explicitly available, SSE-connected client supporting
notification (bit 1) and action (bit 4). History (bit 2) alone selects neither.
There is no per-session target, active-view suppression, claim, or dedicated pipe.

If the same device fills both roles, it receives one `interaction_request` with
`{request,notify:true}`. Separate roles receive an action `interaction_request`
with `notify:false` and a notification `{session_id,request_id,prompt}`. An absent
role gets nothing. **`request_ack` means recorded, not delivered/read.** Requests
remain pending with no recipients, and later frontend connection does not replay
or retry them. Independently, all connected history-capable frontends receive
full `sessions_snapshot` inventories grouped by runtime host ID and host name
on registration, state changes (including request creation and completion), and
removal. Completion appears as `idle`; removal drops the session from the list.
This is SSE-only current state, not question replay or turn-completed notifications.
See the [snapshot contract](client-guide.md#sessions_snapshot).

### Withdraw a question answered locally

If a human answers directly in the local agent harness, withdraw the pending hub
question using its hub `request_id` (not the socket correlation label):

```sh
curl --fail-with-body -sS -X DELETE "$HUB_URL/requests/$REQUEST_ID" \
  -H "Authorization: Bearer $HOST_CREDENTIAL"
```

Only the host enrollment owning the request's still-registered session may cancel.
No WebSocket connection or active lease is required. The body is ignored. Pending
becomes cancelled with 204; repeated owner cancellation returns 204 without another
SSE event, so retrying DELETE after an uncertain response is safe. Unknown/foreign
requests or requests whose session was removed return 404. Already **accepted
frontend answers** return 409, even if delivery failed: cancellation never undoes
an answer. Cancellation racing HTTP answer acceptance has exactly one atomic winner;
if cancellation wins, later answers return 409. Coordinate local input with this
race rather than assuming withdrawal revokes an already accepted answer.

Cancellation affects only that question: it does not change session state,
`updated_at`, or inventory revision, publish a session snapshot, or close a socket.
The adapter must PATCH its next state separately. A best-effort `request_cancelled`
SSE `{request_id,session_id}` dismisses UI on original attempted recipients plus
current selected notification/action clients (deduplicated). Disconnected clients
may miss it; there is no cancellation receipt, replay, or retry delivery. This event
is only for explicit per-request withdrawal, not every lifecycle cancellation.

## Answer receipt and completion

The frontend answers over HTTP; the hub routes the accepted answer to the exact
originating session's current lease using this socket frame:

```json
{"type":"action_response","response":{"id":"<response UUID>","request_id":"<request UUID>","action_id":"reply","payload":{"text":"Proceed"}}}
```

Send a receipt **as soon as the adapter receives the answer**, not after the model
finishes processing it. Adapter receipt does not prove runtime application:

```json
{"id":"receipt-1","type":"response_ack","response_id":"<response UUID>"}
{"type":"response_ack","id":"receipt-1","response_id":"<response UUID>","status":"delivered"}
```

This is different from the state-update `ack`. The first valid receipt generates
`response_status: delivered` to the exact submitting frontend; duplicate receipts
on the same active lease are idempotent and generate no second status event.
Unknown, foreign, failed, or retired-lease receipts error without changing state.

Wait for the hub's `response_ack` **before completing** so the answer cannot be
classified failed due to completion while still unacknowledged. When the actual
turn is done, send `{"id":"done-1","type":"completed"}`. The hub sets idle,
cancels **all** remaining pending questions for that session, fails accepted but
unacknowledged responses, sends the final `ack`, and closes normally with 1000.
Previously queued frames drain first. Completion leaves the session registered;
you can attach again for another interaction. Do not complete merely to report
that one of several outstanding questions was answered.

## Disconnects, restart, and recovery

- A disconnect releases the attachment, not the session; it does not imply idle,
  completion, host inactivity, or unregistering. Reconnect to the same session.
- Pending unanswered questions survive disconnect, but are not redispatched.
  Answers accepted on the departing lease fail if unacknowledged; a replacement
  socket cannot acknowledge or receive an old lease's response by replay.
- Frontend answers are single-resolution: accepted, then delivered or failed.
  Queue-full/disconnected enqueue failures are terminal too; the question does
  not reopen. The adapter must deliberately issue a **new** question if needed.
- Hub restart loses sessions, requests, responses, labels, runtime IDs, activity,
  and availability. Persistent host credentials still work; register a new session.
- There are no heartbeats, automatic expiry, delivery timeout, replay, fallback,
  durable retry log, or exactly-once runtime effects. Do not blindly resubmit
  questions after a lost ack: the original may exist and duplicate labels error;
  a new label can create a second question. Recovery needs adapter/user judgment.

## Minimal Node.js adapter

Use Node 20+ built-in `fetch` and `npm install ws` in your adapter's own project.
Save this as an `.mjs` file there. Set `HUB_URL` and the **previously enrolled**
`HOST_CREDENTIAL` securely. This single-question demonstration prints the answer;
it does not implement your runtime's input mechanism, reconnection, or deletion.
It reports adapter receipt, waits for its receipt ack, then completes the demo turn.

```js
import WebSocket from 'ws';
import { randomUUID } from 'node:crypto';

const base = (process.env.HUB_URL ?? 'http://localhost:8080').replace(/\/$/, '');
const credential = process.env.HOST_CREDENTIAL;
if (!credential) throw new Error('Set the cached HOST_CREDENTIAL');
const authorization = `Bearer ${credential}`;
async function post(path, body, expected) {
  const res = await fetch(base + path, {
    method: 'POST', headers: { Authorization: authorization,
      'Content-Type': 'application/json' }, body: JSON.stringify(body),
  });
  const text = await res.text();
  if (res.status !== expected) throw new Error(`${path}: ${res.status} ${text}`);
  return JSON.parse(text);
}
const session = await post('/sessions/register', { agent: 'node-demo' }, 201);
console.log('Registered session:', session.id);
const url = new URL(`${base}/sessions/${session.id}/ws`);
url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
const ws = new WebSocket(url, { headers: { Authorization: authorization } });
const questionLabel = randomUUID();
let responseID;
let receiptLabel;
let completionSent = false;
const send = (frame) => ws.send(JSON.stringify(frame));
ws.on('open', () => send({ id: questionLabel, type: 'request',
  prompt: 'What should I do next?',
  actions: [{ id: 'reply', kind: 'reply_text', params: {} }],
}));
ws.on('message', (data) => {
  const msg = JSON.parse(data.toString());
  if (msg.type === 'request_ack' && msg.id === questionLabel) {
    console.log('Recorded question:', msg.request_id);
  } else if (msg.type === 'action_response' && !responseID) {
    responseID = msg.response.id;
    receiptLabel = randomUUID();
    send({ id: receiptLabel, type: 'response_ack', response_id: responseID });
    console.log('Adapter received:', msg.response);
    // Production: translate validated payload into your runtime's input here.
  } else if (msg.type === 'response_ack' && msg.id === receiptLabel &&
             msg.response_id === responseID && msg.status === 'delivered' &&
             !completionSent) {
    completionSent = true;
    send({ id: randomUUID(), type: 'completed' });
  } else if (msg.type === 'ack') {
    console.log('State acknowledged:', msg.session.state);
  } else if (msg.type === 'error') {
    console.error('Hub rejected message:', msg);
  }
});
ws.on('error', (err) => { console.error(err.message); process.exitCode = 1; });
ws.on('close', (code) => console.log('Socket closed:', code));
```

## Errors and implementation sources

HTTP controller errors normally use `application/json` and `{"error":"..."}`.
Representative exact messages are `invalid host credential`, `host authentication
unavailable`, `a nonempty agent is required`, `invalid session ID`, `invalid session
state update`, `session not found`, and `session already attached`. Use statuses
for control flow; WebSocket library upgrade rejections can have different formats
(e.g. origin rejection 403, invalid key 400), not controller JSON.

Socket validation errors keep the connection open and do not apply the rejected
mutation: `{"type":"error","id":"<captured label>","error":"invalid session message"}`.
The `id` is omitted when unavailable. Interaction failures use `interaction
unavailable or invalid`; an unavailable state-update session gets `session
unavailable` and a terminal close. Valid mutations are not rolled back if their
ack cannot be queued/written. Both acks and answers share a bounded 16-frame queue.

Close codes: **1000** normal explicit completion; **1003** non-text message;
**1007** invalid UTF-8; **1009** over-limit message. Transport loss, DELETE,
shutdown, or write/queue failure may end abnormally without a close handshake;
1006 is a client-side abnormal-close observation, not a server-sent frame.

Source map (current code wins over historical handoff proposals):
[host routes](../src/routes/host_routes.go), [session routes](../src/routes/session_routes.go),
[host/JSON controller](../src/controllers/hosts.go), [session controller](../src/controllers/sessions.go),
[upgrade controller](../src/controllers/agent_socket.go), [auth](../src/auth/host.go),
[wire types](../src/models/api.go), [domain models](../src/models/models.go),
[host registry](../src/runtime/hosts.go), [session leases](../src/runtime/sessions.go),
[interaction validation/lifecycle](../src/runtime/interactions.go),
[socket protocol](../src/transports/protocol.go), [socket manager](../src/transports/manager.go),
[broker](../src/interactions/broker.go), [selection](../src/runtime/client_destinations.go),
and [server listener](../src/main.go).
