# Homelab stats API

A Go HTTP service that turns Prometheus metrics into JSON for a portfolio panel or iOS widget. Prometheus stores the history; the API needs no database, volume, or Kubernetes credentials.

## Run

Complete the [monitoring setup](../README.md), then run from the project root:

```bash
docker compose up -d --build stats-api
curl --fail 'http://127.0.0.1:8080/api/stats/current'
curl --fail 'http://127.0.0.1:8080/api/stats/history?range=12h'
curl --fail 'http://127.0.0.1:8080/api/stats/services'
curl --fail 'http://127.0.0.1:8080/api/stats' # legacy combined response
```

The host listener is bound to localhost. For public access, set `TUNNEL_TOKEN` in `.env`, configure the Cloudflare tunnel origin as **`http://stats-api:8080`**, and start the connector:

```bash
docker compose up -d cloudflared
curl --fail 'https://YOUR_STATS_HOSTNAME/api/stats'
```

Allow exactly `/api/stats`, `/api/stats/current`, `/api/stats/history`, and `/api/stats/services` through the tunnel and reject other paths. For a regex path rule, use `^/api/stats(/(current|history|services))?$` on the URL path (not the query string); do not broadly allow `/api/*` or expose Prometheus. Permit the history `range` query parameter. Configure Cloudflare edge rate limiting and select which namespaces to publish. For browser access, use a same-origin website proxy or configure an appropriate CORS policy. The API has no authentication or CORS headers.

## Configuration

Set these values in `.env`, then recreate the API with `docker compose up -d stats-api`:

| Compose variable | Default | Description |
|---|---|---|
| `STATS_NAMESPACE_REGEX` | `.*` | Full-label regex for deployment namespaces, such as `apps|media` |
| `STATS_DISK_MOUNTPOINT` | `/` | Exact host filesystem mountpoint |
| `STATS_NETWORK_DEVICE_REGEX` | `(eth\|en\|eno\|ens\|enp\|wlan\|wlp).*` | Full-label regex for network interfaces |

Use `ip -br link` on the host to choose external interfaces. Exclude bridges, veth devices, and loopback to avoid double-counting traffic. A selector matching no metrics returns null, not zero.

When running the binary directly, use `NAMESPACE_REGEX`, `DISK_MOUNTPOINT`, `NETWORK_DEVICE_REGEX`, and `PROMETHEUS_URL` (default `http://host.docker.internal:9090`). The binary listens on port 8080; Compose provides the localhost-only host binding.

## Endpoints

All routes are GET-only (other methods return 405 with `Allow: GET`). Prefer the independent routes for separate widgets:

| Route | Response fields | Upstream queries per refresh |
|---|---|---|
| `/api/stats/current` | `updatedAt`, `rateWindow`, `fresh`, `metrics`, `hardware` | 6 instant queries (5 resource + 1 hardware) |
| `/api/stats/history?range=1h` | `updatedAt`, `history` | 3 CPU/network range queries |
| `/api/stats/services` | `updatedAt`, `fresh`, `deploymentDataFresh`, `deployments` (with working-set memory) | 6 instant queries (5 deployment/scrape + 1 memory) |
| `/api/stats?range=1h` (legacy) | All combined fields listed below | 13 queries |

History `range` accepts exactly **`1h`** or **`12h`**, defaulting to `1h` when omitted or empty. Other values return 400. New routes reject unknown query parameters, duplicate parameters, and malformed query encoding with 400; current and services accept no query parameters. The legacy route retains its existing permissive parsing: unknown parameters are ignored and the first `range` value is used.

The parameter controls chart history only; deployment availability always covers the last 24 hours. Thirty-day availability bars are deferred. Hardware readings and Deployment memory are **widget-only additions**: the legacy `/api/stats` JSON shape, five resource queries, five deployment queries, three history queries, permissive query parsing, and cached payloads remain unchanged. No CPU core counts, image tags, or restart counts are added.

A cold three-widget load now makes **15 upstream requests** (6 current + 3 history + 6 services), versus 13 for one legacy refresh. Cache hits make no upstream requests.

Current `fresh` checks only the five host metrics, not optional hardware collectors; services `fresh` equals `deploymentDataFresh` and does not assert memory coverage or cAdvisor health. Inspect the nullable memory value itself. Legacy `fresh` requires both. History has no aggregate freshness flag: render missing samples as gaps. Each independent response has its own evaluation time; unlike the legacy combined response, separately loaded widgets do not promise a shared timestamp.

### Current metrics

The legacy combined response includes these top-level fields (independent routes return the subsets above):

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

### Hardware (current widget only)

`hardware` contains five arrays: `load1`, `load5`, `load15`, `temperatures`, and `fans`. Every reading has `metric` (the exact source metric name), `labels` (all source labels except `__name__`), and nullable numeric `value`. Labels retain instance, chip, sensor, zone, type, etc. when supplied by the exporter. For example:

```json
{
  "load1": [{"metric": "node_load1", "labels": {"job": "node", "instance": "host:9100"}, "value": 0.7}],
  "load5": [],
  "load15": [],
  "temperatures": [{"metric": "node_hwmon_temp_celsius", "labels": {"job": "node", "instance": "host:9100", "chip": "nvme", "sensor": "temp1"}, "value": 43}],
  "fans": [{"metric": "node_hwmon_fan_rpm", "labels": {"job": "node", "instance": "host:9100", "chip": "board", "sensor": "fan1"}, "value": 900}]
}
```

Loads are the exporter's 1/5/15-minute load averages, **not percentages or normalized by core count**. Temperatures are Celsius and fans are RPM. Sensors are not assumed to be CPU sensors. `node_hwmon_temp_celsius` and `node_thermal_zone_temp` remain distinct sources even if they describe the same physical sensor; do not sum them. Multiple hosts and sensors remain separate readings; array order is not an identity guarantee. Missing collectors, no sensors, and down/stale exporters produce empty arrays (unknown, not zero). Nonfinite individual values are null; a genuine zero reading remains zero.

One instant query selects all sources without aggregation:

```promql
{job="node",__name__=~"node_load1|node_load5|node_load15|node_hwmon_temp_celsius|node_thermal_zone_temp|node_hwmon_fan_rpm"}
and on(instance) ((up{job="node"} == 1) and (timestamp(up{job="node"}) > time() - 90))
```

This uses the same exporter-success/90-second freshness policy as existing host metrics. Sensor availability depends on the host and node-exporter collectors; the API needs no host mounts or direct hardware access. Labels are publicly exposed on this route, so review them before publication.

### History

The `history` object contains:

- `timestamps`: 60 evenly spaced Unix millisecond timestamps spanning the requested range.
- `stepSeconds`: spacing between sample positions.
- `metrics`: `cpuPercent`, `networkReceiveBytesPerSecond`, and `networkTransmitBytesPerSecond`, each containing 60 numbers or nulls aligned with the timestamps.

RAM and disk percentages are current-only. In the legacy combined response, history and current metrics share the evaluation end time in `updatedAt`. Available history depends on Prometheus retention and when collection began. Render null samples as gaps rather than zero or interpolated uptime.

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

Only `/api/stats/services` adds `"memoryWorkingSetBytes": 123456789` (or `null`) to each Deployment row. The legacy row above is unchanged. This is the sum of container **working-set bytes**, not RSS, requests, limits, or a percentage. It includes all observed pods owned through ReplicaSets, including overlapping ReplicaSets during rollouts. StatefulSets, DaemonSets, standalone pods, and external Compose services are excluded; memory never creates additional inventory rows.

The single instant memory query in `services.go` uses these steps:

1. Select `container_memory_working_set_bytes{job="k3s-cadvisor",namespace=~NAMESPACE_REGEX,namespace!="",pod!="",container!="",container!="POD"}`. Gate each series on its cAdvisor instance's `up == 1` with `timestamp(up) > time() - 90`.
2. `max by(namespace,pod,container)` deduplicates scrape copies, then `sum by(namespace,pod)` sums containers. This assumes a container name uniquely identifies the current container within its pod; duplicate copies with differing values use their maximum, not their sum.
3. Select controller-only `kube_pod_owner{owner_kind="ReplicaSet",owner_is_controller="true"} == 1` and `kube_replicaset_owner{owner_kind="Deployment",owner_is_controller="true"} == 1`, both with `job="kube-state-metrics"`, the same namespace filter, and nonempty object/owner names. Gate each on its kube-state-metrics instance's fresh/up scrape. `label_replace` copies `owner_name` to `replicaset` or `deployment`.
4. `max by(namespace,pod,replicaset)` and `max by(namespace,replicaset,deployment)` deduplicate ownership copies. Filter to `count by(namespace,pod) == 1` and `count by(namespace,replicaset) == 1` respectively, dropping ambiguous owners rather than multiplying memory or failing a many-to-many join.
5. Join pod memory `* on(namespace,pod) group_left(replicaset)` to pod owners, then `* on(namespace,replicaset) group_left(deployment)` to ReplicaSet owners. Finally `sum by(namespace,deployment)` combines pods/ReplicaSets. Namespace is part of every aggregation and join key, not just the final display grouping.

There is no zero-fill fallback: absent memory, absent/ambiguous ownership, down/stale cAdvisor or ownership exporters, and nonfinite totals yield null when no valid total remains. The API also suppresses memory when `deploymentDataFresh` is false. A genuine observed zero remains zero, but scaled-to-zero Deployments with no containers usually have null memory. A total covers only matched, observed containers/pods: partial scrape or ownership coverage can produce a partial total, and the API does not infer missing bytes or provide a coverage guarantee. As with other current metrics, the 90-second check is on exporter `up`, not each individual metric sample; normal Prometheus lookback/staleness rules also apply.

Statuses are `healthy` (all desired replicas available), `degraded` (some available), `down` (none available), `scaled-to-zero`, or `unknown`.

Availability is an estimate sampled once per minute over 24 hours, not HTTP uptime. A sample is healthy when all desired replicas are available. Missing observations and scaled-to-zero periods are excluded. `observedSamples24h` indicates coverage, up to 1441 inclusive samples; no observations means null availability. New deployments contribute only their observed lifetime.

### Missing data and errors

Missing or nonfinite metrics are null. Failed scrapes or `up` samples older than 90 seconds exclude current observations; this threshold assumes a 30-second scrape interval. `updatedAt` describes query time, not the exact time of the last scrape.

When deployment data is unavailable, known deployments have `unknown` status and null replica counts. Once old object series expire, the deployment map may be empty; check `deploymentDataFresh` rather than treating an empty map as a healthy cluster.

## Caching and limits

- Each route/range has its own **30-second cache and refresh slot**: current, services, both history ranges, and both legacy ranges (six slots total). Alternating ranges cannot evict one another. Legacy refreshes do not block independent routes or share their caches.
- A global limiter allows **2 requests/second with a burst of 6**, including cache hits and invalid requests. The burst was raised from 5 only to allow two simultaneous three-widget loads; sustained throughput is unchanged. Excess requests receive **429** and `Retry-After: 1`.
- Only **one Prometheus refresh per route/range** runs at a time. Uncached duplicate requests for that slot receive **503** immediately; fresh cached responses remain available. Different slots can refresh concurrently (up to six), with queries within each refresh still sequential. This trades a bounded increase in upstream concurrency for widget and range isolation; host, history, and service queries cannot fail one another's independent responses. Hardware failure affects only the current widget; memory failure affects only the services widget. Neither addition is queried by legacy refreshes. A missing collector returns successful empty/null data, while an upstream HTTP/query error fails the owning route without caching a partial response.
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
go test -race -count=1 ./...
go vet ./...
CGO_ENABLED=0 go build -o /tmp/homelab-stats-api .
```

The Docker build runs tests and produces a static binary. Rebuild after code changes with `docker compose up -d --build stats-api`.
