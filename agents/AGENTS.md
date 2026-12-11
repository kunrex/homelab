# Agent Hub

- Read `.pi/artifacts/agent-hub-go-handoff.md` before changing domain contracts or routing semantics.
- Module: `github.com/kunrex/homelab/agents`; Go 1.26.
- All application source and tests belong under `src/`.
- `src/models`: domain contracts, capability flags, request and response statuses.
- `src/runtime`: pure notification selection; no HTTP or database dependencies.
- Pass notification preference explicitly; keep active views separate from availability.
- `src/env`: centralize environment access and optional local `.env` loading here.
  `godotenv.Load()` populates the process environment without overwriting existing values,
  including empty values. Pass typed configuration values
  to consumers; do not read environment variables elsewhere.
- `src/persistance`: keep this spelling. Own all Postgres initialization here.
- `DATABASE_URL` is required by the config loader; `Init(databaseURL string)` creates and pings a pgxpool with an
  internal timeout, closes on failure, and returns only a verified pool.
- The caller owns closing a successfully initialized pool.
- `src/routes`: Chi routing for frontend and agent APIs; use `net/http` for serving and handler types.
- Route registration functions are called by `New`; put purpose comments above declarations.
- `GET /healthz` is liveness only; it must not query Postgres.
- `src/main.go`: load config, pass its DatabaseURL to Postgres Init, defer Close,
  construct routes, serve on :8080.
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

Unit tests do not verify connectivity to a live Postgres instance.
