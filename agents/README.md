# Agents

## Integration guides

- [Agent and harness adapters](docs/agent-guide.md): host enrollment, session lifecycle,
  WebSocket messages, questions/actions, answer receipts, and a Node.js adapter example.
- [Frontend and client services](docs/client-guide.md): client enrollment/capabilities,
  availability, SSE events (including live host-grouped session inventory), answering
  requests, priority administration, and a Node.js SSE example.

Both guides document the implemented API, including errors, authentication, and
restart/delivery limitations. They distinguish persistent credentials from runtime IDs.

History-capable clients (bit 2) receive full `sessions_snapshot` updates on the existing
SSE stream, independently of availability and notification/action selection. There is
no HTTP session-list route or durable history/replay; frontends replace their inventory
using the snapshot revision and reset revision tracking on each `connected` event.

## Deployment

Requires Docker Buildx, k3s, kubectl with Kustomize support, an installed Tailscale
Kubernetes operator, and an existing external Postgres database. Build/import on
the k3s node that will run the pod; the image must be available on every eligible
node. No database or PVC is provisioned.

From this directory:

```sh
cp .env.example .env
# Edit .env: set DATABASE_URL for the existing database and optionally ADMIN_TOKEN.
./build.sh
kubectl apply -k .
```

Keep `.env` untracked. Kustomize generates a hashed Secret and rewrites the
Deployment reference, so configuration changes trigger a rollout. Environment
variables are injected with `envFrom`; `.env` is never mounted or copied into the
image. Use plain `KEY=value` entries in `.env`: Kustomize does not perform dotenv
quote removal, shell expansion, or variable interpolation. Do not publish rendered
manifests: they contain Secret data.

The build context allows only `go.mod`, `go.sum`, and `src/`, including embedded
migration SQL. The runtime image runs as nonroot and includes CA certificates for
Postgres TLS; configure TLS in `DATABASE_URL` as appropriate for your database.

To release a new version:

```sh
IMAGE_TAG=v2 ./build.sh
# Set images[0].newTag to v2 in kustomization.yaml, then:
kubectl apply -k .
```

`IMAGE_NAME` and `IMAGE_TAR` also override the build defaults (`agents` and
`/tmp/agents.tar`); keep the manifest image name aligned if overriding it. The
script can run from any working directory and does not modify manifests. If k3s
is unavailable, it exits with an error reporting the exported archive path.

The Service exposes HTTP port 8080 through Tailscale at hostname `agents`.
Tailscale encrypts network transport; this does not configure application HTTPS.
Health probes use `/healthz` (not a database readiness check), with a 150-second
startup allowance for migrations. One replica and `Recreate` avoid overlapping
pods during updates; updates interrupt service and restart process-local state.
