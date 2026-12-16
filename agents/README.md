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

## Configuration and local commands

The application reads `PGHOST`, `PGUSER`, `PGPASSWORD`, and `PGDATABASE` (all
required and nonempty). `PGPORT` defaults to `5432` when unset and must be an
integer from 1 to 65535. `PGSSLMODE` defaults to `require` when unset; supported
values are `disable`, `allow`, `prefer`, `require`, `verify-ca`, and `verify-full`.
Explicit empty values do not use defaults. Credentials and database names are
safely URL-encoded in code, including special characters; use a raw IPv6 address
such as `::1` for `PGHOST`. The old application connection-URL input is no longer
accepted. Optional `ADMIN_TOKEN` is a separate high-entropy Bearer secret; empty
or missing disables admin access.

Use `verify-full` for TLS with server certificate and hostname validation in
production. `prefer` can fall back to plaintext; `require` requires encryption
but does not by itself guarantee server identity validation. The example uses
`disable` only for local development. Never log or publish passwords, tokens,
or the derived connection URL.

An optional local `.env` is loaded with godotenv; existing process values take
precedence, including explicitly empty values. Copy `.env.example` and customize
it locally. Keep `.env` untracked. Then, from this directory:

```sh
go build -o agents ./src
./agents setup
./agents run
# Alternatively: go run ./src setup, then go run ./src run
```

The external database and login must already exist. `setup` applies all pending
embedded Goose SQL files from `src/migrations` and exits without starting HTTP.
It is idempotent and does not provision databases or users. `run` connects and
serves HTTP on port 8080; it never runs migrations or creates Goose metadata.
Run setup before first use and after upgrading migrations. There is no automatic
schema-version check on server startup. Both commands require configuration;
missing, extra, or unknown command arguments fail with `agents <setup|run>` usage.

The only connection-URL environment exception is the test-only opt-in
`TEST_DATABASE_URL`, read independently without loading `.env`. Integration tests
create and remove isolated schemas; ordinary unit tests require no live database.

## Deployment

Requires Docker Buildx, k3s, kubectl with Kustomize support, an installed Tailscale
Kubernetes operator, and an existing external Postgres database. Build/import on
the k3s node that will run the pod; the image must be available on every eligible
node. No database or PVC is provisioned.

From this directory:

```sh
cp .env.example .env
# Edit .env: set the PG* components for the existing database and optionally ADMIN_TOKEN.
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
Postgres TLS; configure `PGSSLMODE` as appropriate for your database.
The image defaults to `run`; `docker run ... <image> setup` overrides that command
for migrations (provide the same database environment to both commands).

The Deployment runs `setup` in an `agents-setup` init container using the same
image and Secret as the main `run` container. Kustomize image tag changes apply
to both. Setup runs idempotently on each pod creation and must succeed before the
server starts; the main server never applies DDL.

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
startup allowance for the server after init-container setup completes. One replica and `Recreate` avoid overlapping
pods during updates; updates interrupt service and restart process-local state.
