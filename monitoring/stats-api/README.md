# Homelab stats API

A Go HTTP service that turns Prometheus metrics into JSON for a portfolio panel or iOS widget. Prometheus stores the history; the API needs no database, volume, or Kubernetes credentials.

## Run

Complete the [monitoring setup](../README.md), then run from the project root:

```bash
docker compose up -d --build node-exporter stats-api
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
| `/api/stats/current` | `updatedAt`, `rateWindow`, `fresh`, `metrics`, `load`, `processCount` | 7 instant queries (5 resource + 1 load + 1 process count) |
| `/api/stats/history?range=1h` | `updatedAt`, `history` | 3 CPU/network range queries |
| `/api/stats/services` | `updatedAt`, `fresh`, `deploymentDataFresh`, `deployments` (with working-set memory and 30 daily availability bars) | 9 queries (5 deployment/scrape + 1 memory instant, 3 daily range) |
| `/api/stats?range=1h` (legacy) | All combined fields listed below | 13 queries |

History `range` accepts exactly **`1h`** or **`12h`**, defaulting to `1h` when omitted or empty. Other values return 400. New routes reject unknown query parameters, duplicate parameters, and malformed query encoding with 400; current and services accept no query parameters. The legacy route retains its existing permissive parsing: unknown parameters are ignored and the first `range` value is used.

The parameter controls chart history only; `availabilityPercent24h` still covers the rolling last 24 hours. Services additionally returns 30 completed UTC calendar days (below). Load readings, process count, Deployment memory, and daily bars are **widget-only additions**: the legacy `/api/stats` JSON shape, five resource queries, five deployment queries, three history queries, permissive query parsing, and cached payloads remain unchanged. No CPU core counts, image tags, or restart counts are added.

A cold three-widget load makes **19 upstream requests** (7 current + 3 history + 9 services), versus 13 for one legacy refresh. Cache hits make no upstream requests. Daily collection uses three fixed queries for all namespace-scoped Deployments together, not per Deployment or per day.

Current `fresh` checks only the five host resource metrics; it excludes `load` and `processCount` completeness; services `fresh` equals `deploymentDataFresh` and does not assert memory coverage, historical daily coverage, or cAdvisor health. Inspect the nullable memory value itself. Legacy `fresh` requires both. History has no aggregate freshness flag: render missing samples as gaps. Each independent response has its own evaluation time; unlike the legacy combined response, separately loaded widgets do not promise a shared timestamp.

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

### Load (current widget only)

`load` contains only three arrays: `load1`, `load5`, and `load15`. Every reading has `metric` (the exact source metric name), `labels` (all source labels except `__name__`), and nullable numeric `value`. Labels retain job, instance, etc. when supplied by the exporter. For example:

```json
{
  "load1": [{"metric": "node_load1", "labels": {"job": "node", "instance": "host:9100"}, "value": 0.7}],
  "load5": [],
  "load15": []
}
```

Loads are the exporter's 1/5/15-minute load averages, **not percentages or normalized by core count**. Temperatures and fans are not exposed. Multiple hosts remain separate readings; array order is not an identity guarantee. Missing collectors and down/stale exporters produce empty arrays (unknown, not zero). Nonfinite individual values are null; a genuine zero reading remains zero.

One instant query selects all sources without aggregation:

```promql
{job="node",__name__=~"node_load1|node_load5|node_load15"}
and on(instance) ((up{job="node"} == 1) and (timestamp(up{job="node"}) > time() - 90))
```

This uses the same exporter-success/90-second freshness policy as existing host metrics. Load availability depends on the host and node-exporter collectors; the API needs no host mounts or direct hardware access. Labels are publicly exposed on this route, so review them before publication.

### Process count (current widget only)

Top-level `processCount` is a nullable number: for example, `"processCount": 237`, `"processCount": 0`, or `"processCount": null`. It counts current host processes using **`node_processes_pids`**, not runnable processes (`node_procs_running`), cumulative forks (`node_forks_total`), or threads. It is not nested inside `metrics` or `load`, and is absent from history, services, and legacy responses. The old top-level `hardware` key is absent from current too.

One additional fixed instant query selects `job="node"` instances with `up == 1` and `timestamp(up) > time() - 90`, the same selected host scope as the aggregated resource metrics. Each process metric must also be newer than 90 seconds and have `node_scrape_collector_success{collector="processes"} == 1` newer than 90 seconds. `max by(instance)` deduplicates scrape copies (differing copies use their maximum); the API then sums across selected instances. Distinct instance labels are assumed to identify distinct hosts. Down/stale exporters are excluded, as for resource metrics. If any selected instance lacks a fresh process metric or successful collector, an `unless` completeness guard suppresses the whole result rather than reporting an incomplete count. No selected instances also yields null. Every returned count must be finite, nonnegative, and integral, and the total must be finite; invalid data yields null, while true zero stays zero. `fresh` still describes only the five resource metrics, not process-count completeness.

Compose enables node-exporter's **`--collector.processes`**, which scans the already-mounted host `/proc` through `--path.procfs=/host/proc`. The API reads Prometheus only: no new host mounts, process access, or client query input. This collector adds per-scrape `/proc` traversal cost proportional to process population; monitor exporter scrape duration on busy hosts. A permission/read failure can leave an incomplete PID count, so collector success is required even when a PID metric exists. Apply both container changes with `docker compose up -d --build node-exporter stats-api`, then allow a successful Prometheus scrape and the current widget's 30-second cache to expire. Until then the count may be null. An upstream query error returns an uncached current-only 503; missing/stale/failed collector data instead returns a successful nullable count.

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

Only `/api/stats/services` adds `"memoryWorkingSetBytes": 123456789` (or `null`) and `"availabilityDays": [...]` to each Deployment row. The legacy row above is unchanged. Daily semantics are documented below; memory semantics follow here. This is the sum of container **working-set bytes**, not RSS, requests, limits, or a percentage. It includes all observed pods owned through ReplicaSets, including overlapping ReplicaSets during rollouts. StatefulSets, DaemonSets, standalone pods, and external Compose services are excluded; memory never creates additional inventory rows.

The single instant memory query in `services.go` uses these steps:

1. Select `container_memory_working_set_bytes{job="k3s-cadvisor",namespace=~NAMESPACE_REGEX,namespace!="",pod!="",container!="",container!="POD"}`. Gate each series on its cAdvisor instance's `up == 1` with `timestamp(up) > time() - 90`.
2. `max by(namespace,pod,container)` deduplicates scrape copies, then `sum by(namespace,pod)` sums containers. This assumes a container name uniquely identifies the current container within its pod; duplicate copies with differing values use their maximum, not their sum.
3. Select controller-only `kube_pod_owner{owner_kind="ReplicaSet",owner_is_controller="true"} == 1` and `kube_replicaset_owner{owner_kind="Deployment",owner_is_controller="true"} == 1`, both with `job="kube-state-metrics"`, the same namespace filter, and nonempty object/owner names. Gate each on its kube-state-metrics instance's fresh/up scrape. `label_replace` copies `owner_name` to `replicaset` or `deployment`.
4. `max by(namespace,pod,replicaset)` and `max by(namespace,replicaset,deployment)` deduplicate ownership copies. Filter to `count by(namespace,pod) == 1` and `count by(namespace,replicaset) == 1` respectively, dropping ambiguous owners rather than multiplying memory or failing a many-to-many join.
5. Join pod memory `* on(namespace,pod) group_left(replicaset)` to pod owners, then `* on(namespace,replicaset) group_left(deployment)` to ReplicaSet owners. Finally `sum by(namespace,deployment)` combines pods/ReplicaSets. Namespace is part of every aggregation and join key, not just the final display grouping.

There is no zero-fill fallback: absent memory, absent/ambiguous ownership, down/stale cAdvisor or ownership exporters, and nonfinite totals yield null when no valid total remains. The API also suppresses memory when `deploymentDataFresh` is false. A genuine observed zero remains zero, but scaled-to-zero Deployments with no containers usually have null memory. A total covers only matched, observed containers/pods: partial scrape or ownership coverage can produce a partial total, and the API does not infer missing bytes or provide a coverage guarantee. As with other current metrics, the 90-second check is on exporter `up`, not each individual metric sample; normal Prometheus lookback/staleness rules also apply.

Statuses are `healthy` (all desired replicas available), `degraded` (some available), `down` (none available), `scaled-to-zero`, or `unknown`.

Availability is an estimate sampled once per minute over 24 hours, not HTTP uptime. A sample is healthy when all desired replicas are available. Missing observations and scaled-to-zero periods are excluded. `observedSamples24h` indicates coverage, up to 1441 inclusive samples; no observations means null availability. New deployments contribute only their observed lifetime.

### Daily availability (services widget only)

Every visible current Deployment has **30** `availabilityDays` entries, oldest first, even with no historical data. There is no frontend in this repository: these are API bar data only. Only current Deployment inventory from the existing namespace-scoped desired-replica query is enumerated; historical-only/deleted workloads, other workload kinds, and Compose services never add rows. A deleted/recreated Deployment with the same namespace/name shares that name's retained history (there is no UID join).

Example day in a Deployment's `availabilityDays` array:

```json
{
  "date": "2026-11-24",
  "availabilityPercent": 98.5,
  "activeSamples": 1200,
  "scaledToZeroSamples": 120,
  "observedSamples": 1320,
  "expectedSamples": 1440,
  "coveragePercent": 91.66666666666667,
  "partial": true
}
```

- `date` identifies a completed **UTC calendar day**, from 00:00 inclusive to next midnight exclusive. Today's incomplete day is omitted. Each bar samples 00:00, 00:01, …, 23:59 UTC: exactly **1440 expected minute positions**, including leap days/year boundaries, with no DST or adjacent-day overlap.
- This measures **replica readiness, not HTTP uptime**. An active sample requires finite nonnegative desired and available counts with desired > 0. It is healthy (1) if available >= desired, otherwise unhealthy (0). `availabilityPercent` is 100 times the mean of those active observations; its denominator is **`activeSamples`**, not 1440. It is null if there are no active observations or the returned average is missing/nonfinite/invalid. Never infer 100% uptime from a partially observed day.
- `scaledToZeroSamples` counts finite observed desired == 0 independently of available replicas. These minutes are explicitly observed but **excluded from active availability**; an entirely scaled-to-zero day has null availability, 0 active samples, and 1440 scaled-to-zero samples, not 0% or 100% readiness. Mixed days expose both counts. This direct zero-desired query distinguishes scale-to-zero from missing without requiring extra queries for all desired/active-desired counts.
- `observedSamples = activeSamples + scaledToZeroSamples`. **Coverage denominator is always `expectedSamples = 1440`**; `coveragePercent = 100 * observedSamples / 1440`. `partial` is true whenever observedSamples < 1440, including entirely unknown days. Coverage measures classifiable minute positions, not raw scrape count or workload lifetime. Missing desired, missing available while active, failed/stale exporters, not-yet-created workloads, and expired retention are unknown positions. No fill, interpolation, or extrapolation is applied. Missing history has null availability, all observed counts/coverage zero, expectedSamples 1440, partial true.
- Invalid/nonfinite/negative/fractional/out-of-range returned counts contribute no known coverage. Inconsistent active+zero totals above 1440 are discarded for that day, not clamped to complete coverage. A missing/nonfinite average remains null even if independently returned counts report coverage. Current `fresh`/`deploymentDataFresh` are not historical coverage flags, and current scrape failure does not erase retained daily history for still-visible rows.

The three fixed PromQL range queries in `availability.go` evaluate **daily average health, daily count health, and daily count zero desired** at 1-day steps, returning only 30 points per series. Each uses `[86399s:1m]`, evaluated at **23:59 UTC** for that day: the earliest included minute boundary is 00:00, never the previous day's 23:59. This deliberately avoids the 1441-position boundary problem of a `[24h:1m]` subquery evaluated at midnight. Day endpoints use explicit UTC times; no dependence on the caller's timezone or a moving rolling window.

Before aggregation, each desired/available scrape copy is filtered to finite nonnegative values and gated on its own instance's successful kube-state-metrics `up` sample newer than 90 seconds at the historical minute. `max by(namespace,deployment)` deduplicates copies, and all Deployment selectors include the configured namespace regex. Normal Prometheus metric lookback/staleness rules still apply: the 90-second freshness check is on `up`, not each replica metric, and minute sampling is an estimate rather than continuous observation. This stricter daily gate does not alter the legacy rolling 24-hour queries or their inclusive sample count.

#### Retention and query cost

Compose explicitly sets Prometheus **`--storage.tsdb.retention.time=35d`**, beyond the 30 completed-day window (whose earliest minute is almost 31 days old late in the current day). The usual 15-day default is insufficient. **Provision storage headroom for all retained series**, not just Deployments, before recreating Prometheus to apply this flag; then rebuild/recreate stats-api for the API change. For example, on the monitoring host after capacity review: `docker compose up -d prometheus` and `docker compose up -d --build stats-api`. Do not remove the persistent volume. Increasing retention cannot recover already deleted samples; full history needs time to accumulate, and new Deployments still have partial/unknown history. Other retention-size or external storage policies may further limit available data.

A small query count is not a cheap-query guarantee: each services cache miss evaluates roughly **43,200 minute positions per retained Deployment per expression**, with repeated replica/freshness work across the three queries. Responses are compact, but Prometheus CPU/memory and storage reads can be substantial. The existing 30-second services cache/refresh lock avoids duplicate concurrent work within that slot; daily results are not separately cached across refreshes. Every services refresh still recomputes all three sequentially under the **5-second per-request timeout and 20-second total deadline**. A timeout/query error yields an uncached 503 for services only, never fabricated bars or a partial successful response. A small/slow host may require an explicitly designed recording-rule or longer-lived daily-cache phase if measurements show these limits are exceeded; neither is silently introduced here. **Actual disk capacity and live 30-day query performance have not been verified**. Review Prometheus query duration/resource usage after an operator-approved redeploy.

### Missing data and errors

Missing or nonfinite metrics are null. Failed scrapes or `up` samples older than 90 seconds exclude current observations; this threshold assumes a 30-second scrape interval. `updatedAt` describes query time, not the exact time of the last scrape.

When deployment data is unavailable, known deployments have `unknown` status and null replica counts. Once old object series expire, the deployment map may be empty; check `deploymentDataFresh` rather than treating an empty map as a healthy cluster.

## Caching and limits

- Each route/range has its own **30-second cache and refresh slot**: current, services, both history ranges, and both legacy ranges (six slots total). Alternating ranges cannot evict one another. Legacy refreshes do not block independent routes or share their caches.
- A global limiter allows **2 requests/second with a burst of 6**, including cache hits and invalid requests. The burst was raised from 5 only to allow two simultaneous three-widget loads; sustained throughput is unchanged. Excess requests receive **429** and `Retry-After: 1`.
- Only **one Prometheus refresh per route/range** runs at a time. Uncached duplicate requests for that slot receive **503** immediately; fresh cached responses remain available. Different slots can refresh concurrently (up to six), with queries within each refresh still sequential. This trades a bounded increase in upstream concurrency for widget and range isolation; host, history, and service queries cannot fail one another's independent responses. Load or process-query failure affects only the current widget; memory or daily-query failure affects only the services widget. None of these additions is queried by legacy refreshes. A missing collector returns successful empty/null data, while an upstream HTTP/query error fails the owning route without caching a partial response.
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
