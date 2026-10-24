# Homelab stats API

A Go HTTP service that turns Prometheus metrics into JSON for a portfolio panel or iOS widget. Prometheus stores the history; the API needs no database, volume, or Kubernetes credentials.

## Run

Complete the [monitoring setup](../README.md), then run from the project root:

```bash
docker compose up -d --build stats-api
curl --fail 'http://127.0.0.1:8080/api/stats'
curl --fail 'http://127.0.0.1:8080/api/stats?range=12h'
```

The host listener is bound to localhost. For public access, set `TUNNEL_TOKEN` in `.env`, configure the Cloudflare tunnel origin as **`http://stats-api:8080`**, and start the connector:

```bash
docker compose up -d cloudflared
curl --fail 'https://YOUR_STATS_HOSTNAME/api/stats'
```

Allow `/api/stats` through the tunnel and reject other paths. Configure Cloudflare edge rate limiting and select which namespaces to publish. For browser access, use a same-origin website proxy or configure an appropriate CORS policy. The API has no authentication or CORS headers.

## Configuration

Set these values in `.env`, then recreate the API with `docker compose up -d stats-api`:

| Compose variable | Default | Description |
|---|---|---|
| `STATS_NAMESPACE_REGEX` | `.*` | Full-label regex for deployment namespaces, such as `apps|media` |
| `STATS_DISK_MOUNTPOINT` | `/` | Exact host filesystem mountpoint |
| `STATS_NETWORK_DEVICE_REGEX` | `(eth\|en\|eno\|ens\|enp\|wlan\|wlp).*` | Full-label regex for network interfaces |

Use `ip -br link` on the host to choose external interfaces. Exclude bridges, veth devices, and loopback to avoid double-counting traffic. A selector matching no metrics returns null, not zero.

When running the binary directly, use `NAMESPACE_REGEX`, `DISK_MOUNTPOINT`, `NETWORK_DEVICE_REGEX`, and `PROMETHEUS_URL` (default `http://host.docker.internal:9090`). The binary listens on port 8080; Compose provides the localhost-only host binding.

## Endpoint

**`GET /api/stats?range=1h`** returns current resource usage, chart history, and deployments grouped by namespace.

`range` accepts exactly **`1h`** or **`12h`**, defaulting to `1h` when omitted or empty. Other values return 400. The parameter controls chart history only; deployment availability always covers the last 24 hours.

### Current metrics

The response includes these top-level fields:

| Field | Description |
|---|---|
| `updatedAt` | UTC query evaluation time |
| `rateWindow` | CPU and network smoothing window: `5m` |
| `fresh` | Whether all current resource metrics and the deployment scrape are available |
| `deploymentDataFresh` | Whether the kube-state-metrics scrape is available |
| `metrics` | Current resource values |
| `history` | Chart timestamps and series |
| `deployments` | Deployment lists keyed by namespace |

Example `metrics` object:

```json
{
  "cpuPercent": 18.4,
  "memoryPercent": 62.1,
  "diskPercent": 34.5,
  "networkReceiveBytesPerSecond": 1200,
  "networkTransmitBytesPerSecond": 450
}
```

CPU is utilization averaged across this host's cores. Memory is RAM usage calculated from `MemAvailable`. Disk is used space on the selected filesystem, calculated as `(size - available) / size`, including reserved space. Network values are bytes per second summed across the selected interfaces.

CPU and network use five-minute rate windows, not averages over each chart interval. Resource metrics describe the monitored host, not the entire cluster.

### History

The `history` object contains:

- `timestamps`: 60 evenly spaced Unix millisecond timestamps spanning the requested range.
- `stepSeconds`: spacing between sample positions.
- `metrics`: `cpuPercent`, `networkReceiveBytesPerSecond`, and `networkTransmitBytesPerSecond`, each containing 60 numbers or nulls aligned with the timestamps.

RAM and disk percentages are current-only. History and current metrics share the evaluation end time in `updatedAt`. Available history depends on Prometheus retention and when collection began. Render null samples as gaps rather than zero or interpolated uptime.

### Deployments

Each namespace contains a list of deployments:

```json
{
  "apps": [{
    "name": "website",
    "desiredReplicas": 2,
    "availableReplicas": 2,
    "status": "healthy",
    "availabilityPercent24h": 99.5,
    "observedSamples24h": 1400
  }]
}
```

Statuses are `healthy` (all desired replicas available), `degraded` (some available), `down` (none available), `scaled-to-zero`, or `unknown`.

Availability is an estimate sampled once per minute over 24 hours, not HTTP uptime. A sample is healthy when all desired replicas are available. Missing observations and scaled-to-zero periods are excluded. `observedSamples24h` indicates coverage, up to 1441 inclusive samples; no observations means null availability. New deployments contribute only their observed lifetime.

### Missing data and errors

Missing or nonfinite metrics are null. Failed scrapes or `up` samples older than 90 seconds exclude current observations; this threshold assumes a 30-second scrape interval. `updatedAt` describes query time, not the exact time of the last scrape.

When deployment data is unavailable, known deployments have `unknown` status and null replica counts. Once old object series expire, the deployment map may be empty; check `deploymentDataFresh` rather than treating an empty map as a healthy cluster.

## Caching and limits

- Each allowed range has its own **30-second cache**, so alternating ranges cannot evict each other's response.
- A global limiter allows **2 requests/second with a burst of 5**, including cache hits and invalid requests. Excess requests receive **429** and `Retry-After: 1`.
- Only **one Prometheus refresh** runs at a time. Uncached requests during a refresh receive **503** immediately; fresh cached responses remain available.
- Upstream failures and timeouts return **503** without caching the error. Rejected requests and errors use `Cache-Control: no-store`. Retry with a short delay and jitter.
- A refresh has a 20-second deadline and each upstream request has a 5-second timeout. HTTP header reads time out after 5 seconds, request reads after 10 seconds, writes after 30 seconds, and idle connections after 60 seconds. Headers are limited to 16 KiB plus Go's parser allowance.
- Query expressions are fixed; clients cannot submit PromQL.

The limiter is shared across clients and resets on restart. It ignores forwarded client-IP headers. An attacker can consume the shared allowance, so use Cloudflare edge protection as well; application limits do not prevent traffic floods or connection exhaustion.

## Container security

The API runs as UID/GID 65534 in a scratch image with a read-only filesystem, no Linux capabilities, and privilege escalation disabled. Compose caps it at **0.5 CPU, 128 MiB RAM, no extra swap, and 64 processes/threads**. `GOMEMLIMIT=96MiB` sets a soft Go memory target below the container cap. These limits do not cap Prometheus itself.

Cloudflared runs as UID/GID 65532 with the same filesystem, privilege, and resource restrictions. It connects to the API over `stats-public`, without joining Grafana's `monitoring` network. It needs outbound internet access, not inbound host ports, host mounts, Kubernetes credentials, or ICMP permissions. Bridge separation does not replace firewall rules protecting host/LAN services.

Keep `.env` restricted with `chmod 600 .env`. The tunnel token is passed through the environment and remains visible to Docker administrators. Do not share expanded `docker compose config` output.

## Development

```bash
cd stats-api
go test -race ./...
go vet ./...
CGO_ENABLED=0 go build -o /tmp/homelab-stats-api .
```

The Docker build runs tests and produces a static binary. Rebuild after code changes with `docker compose up -d --build stats-api`.
