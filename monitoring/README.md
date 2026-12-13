# Homelab monitoring

Prometheus collects host and Kubernetes metrics, Grafana provides private dashboards over Tailscale, and a [Go stats API](stats-api/README.md) serves a public summary through Cloudflare Tunnel.

Run Docker Engine and k3s on the same Linux control-plane host. Monitoring containers run independently of k3s, so host metrics remain available during a k3s service outage. A host outage takes down both.

## Services

- **Prometheus:** stores metrics and scrapes node-exporter, the local k3s API, kubelet cAdvisor, and kube-state-metrics.
- **node-exporter:** reports host CPU, RAM, disk, network, load, and process metrics on `127.0.0.1:9100`.
- **kube-state-metrics:** runs in Kubernetes and reports cluster-wide object state, including deployments and replicas.
- **Grafana:** queries Prometheus and serves dashboards through Tailscale Serve. No host port is published; Funnel is disabled.
- **Stats API:** serves independent `/api/stats/current`, `/api/stats/history?range=1h|12h`, and `/api/stats/services` widgets for current usage plus labeled `load` readings and nullable top-level `processCount`, 60-point CPU/network history, and deployment health plus working-set memory and 30 daily availability bars by namespace. Availability measures replica readiness, **not HTTP uptime**. Load, process count, memory, and daily bars are Prometheus-backed; unavailable readings stay unknown. Legacy `/api/stats` still returns its unchanged combined response without these additions. Its host port is bound to `127.0.0.1:8080`.
- **cloudflared:** connects Cloudflare to the stats API over the dedicated `stats-public` Docker network, separate from Grafana's `monitoring` network.

Resource metrics cover this host, while deployment state covers the cluster. To monitor additional hosts, deploy node-exporter on each and add their node/kubelet scrape targets with appropriate TLS and firewall rules.

## Requirements

- Linux Docker Engine and a current Docker Compose plugin.
- An admin `kubectl` context for the k3s cluster. Use `sudo k3s kubectl` if needed; keep the admin kubeconfig private.
- Bash, curl, GNU base64, and sudo.
- Tailscale with MagicDNS, HTTPS, and permission to register `tag:monitoring` and access Grafana on port 443.
- A Cloudflare Tunnel token and a domain configured in Cloudflare.
- Helm 3 only if regenerating kube-state-metrics manifests.

## Network protection

**Restrict Prometheus port 9090 before starting the containers.** It listens on all host interfaces without HTTP authentication so Grafana and the stats API can reach it through the Docker host gateway. Allow loopback and the required `monitoring` bridge sources; deny other LAN/WAN clients. Do not port-forward it. Host-network containers use host firewall rules rather than Docker published-port rules.

**Restrict kube-state-metrics NodePort 30080 on every cluster node.** It serves unauthenticated object metadata. Allow the Prometheus host and deny untrusted sources. Check kube-proxy/forwarding rules as well as host INPUT rules; NodePort traffic can bypass simple ufw rules.

Docker bridge separation is not a firewall for host or LAN services. Keep the tunnel off the monitoring network and maintain host firewall restrictions. Tailscale and cloudflared both require outbound internet access.

## 1. Configure the environment

Run the setup commands from this directory on the Linux k3s/Docker host. Create `.env` from `sample.env` if you do not already have one:

```bash
cp sample.env .env
chmod 600 .env
kubectl get nodes -o wide
kubectl get services -A -o 'custom-columns=NAMESPACE:.metadata.namespace,NAME:.metadata.name,NODEPORTS:.spec.ports[*].nodePort'
```

Set these values in `.env`:

| Variable | Value |
|---|---|
| `K3S_NODE_IP` | This control-plane host's Kubernetes InternalIP |
| `TS_AUTHKEY` | Tailscale auth key authorized for `tag:monitoring` |
| `GF_SERVER_ROOT` | Full Grafana tailnet URL, such as `https://grafana.YOUR-TAILNET.ts.net/` |
| `GF_PLUGINS_PREINSTALL` | Optional comma-separated Grafana plugin IDs |
| `TUNNEL_TOKEN` | Cloudflare Tunnel token |
| `STATS_NAMESPACE_REGEX` | Namespaces to publish; for example `apps\|media` (default: all) |
| `STATS_DISK_MOUNTPOINT` | Filesystem mountpoint to report (default: `/`) |
| `STATS_NETWORK_DEVICE_REGEX` | Host interfaces to include in network rates |

Select external network interfaces, not bridges, veth devices, or loopback. See the [stats API configuration](stats-api/README.md#configuration) for defaults.

Never commit `.env` or `credentials/`. Use `docker compose config --quiet` to validate configuration without printing expanded tokens.

## 2. Install Kubernetes resources

The kube-state-metrics manifests use chart **8.6.0**, application **v2.20.0**, targeting Kubernetes **1.36**. Check the upstream [compatibility matrix](https://github.com/kubernetes/kube-state-metrics/blob/v2.20.0/README.md#compatibility-matrix) when upgrading.

Confirm NodePort `30080` is free. If changing it, update `kube-state-metrics/values.yaml`, regenerate the manifests, and update the target in `prometheus.yaml`.

```bash
kubectl apply -f kube-state-metrics/namespace.yaml
kubectl apply --dry-run=server -k .
kubectl apply -k .
kubectl -n monitoring rollout status deployment/kube-state-metrics --timeout=180s
```

This installs kube-state-metrics and its list/watch RBAC, plus a separate `kube-system/prometheus` ServiceAccount, scrape RBAC, and token Secret. Prometheus has access to `nodes/metrics` and `/metrics`, not `nodes/proxy`. No Prometheus Operator or Helm installation is required for this step.

## 3. Populate `credentials/`

Prometheus needs two local files:

```text
credentials/
├── k8s-token
└── k3s-server-ca.crt
```

Kubernetes populates `secret/prometheus-token`; export its token and copy the k3s server CA on the Linux host:

```bash
(
  set -euo pipefail
  umask 077
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT

  kubectl -n kube-system wait --for=jsonpath='{.data.token}' \
    secret/prometheus-token --timeout=120s
  kubectl -n kube-system get secret prometheus-token \
    -o jsonpath='{.data.token}' | base64 --decode > "$tmp/k8s-token"
  test -s "$tmp/k8s-token"

  sudo install -d -o root -g 65534 -m 0750 credentials
  sudo install -o root -g 65534 -m 0640 "$tmp/k8s-token" credentials/k8s-token
  sudo install -o root -g 65534 -m 0644 \
    /var/lib/rancher/k3s/server/tls/server-ca.crt credentials/k3s-server-ca.crt
)
```

Adjust the CA path for a nondefault k3s data directory. Copy the **server CA certificate**, never a private key. UID/GID 65534 allows the non-root Prometheus container to read the token. Adapt ownership or labels for rootless Docker, user-namespace remapping, or SELinux without making the token world-readable.

The credential directory is mounted read-only. Kubernetes manifests do not populate local files; repeat the export when rotating credentials. Do not substitute a short-lived `kubectl create token` output without arranging renewal.

### Check Kubernetes access

```bash
kubectl auth can-i get nodes/metrics --as=system:serviceaccount:kube-system:prometheus
kubectl auth can-i get /metrics --as=system:serviceaccount:kube-system:prometheus
kubectl auth can-i get nodes/proxy --as=system:serviceaccount:kube-system:prometheus
# Expected: yes, yes, no.

(
  set -euo pipefail
  umask 077
  header=$(mktemp)
  trap 'rm -f "$header"' EXIT
  printf 'Authorization: Bearer %s\n' "$(sudo head -n 1 credentials/k8s-token)" > "$header"
  for endpoint in \
    https://127.0.0.1:6443/metrics \
    https://127.0.0.1:10250/metrics \
    https://127.0.0.1:10250/metrics/cadvisor; do
    sudo curl --fail --silent --show-error \
      --cacert credentials/k3s-server-ca.crt --header "@$header" \
      "$endpoint" -o /dev/null
    printf 'Verified %s\n' "$endpoint"
  done
)
```

For TLS errors, check the server CA and serving certificate names. For 401/403 responses, check token issuance, RBAC, and kubelet token-webhook authentication/authorization. Do not disable certificate verification.

k3s components share a per-process metrics registry, so the ordinary `/metrics` endpoint is scraped once. cAdvisor uses a separate endpoint. See [k3s metrics](https://docs.k3s.io/reference/metrics) before adding component scrape jobs that could duplicate series.

## 4. Start the containers

Replace `YOUR_NODE_INTERNAL_IP` with `K3S_NODE_IP`:

```bash
curl --fail http://YOUR_NODE_INTERNAL_IP:30080/metrics
docker compose config --quiet
docker compose run --rm --no-deps --entrypoint promtool prometheus \
  check config /etc/prometheus/prometheus.yaml
docker compose up -d --build
docker compose ps
docker compose logs --tail=100 prometheus grafana tailscale stats-api cloudflared
```

Check Prometheus and the stats API locally:

```bash
curl --fail http://127.0.0.1:9090/-/ready
curl --fail http://127.0.0.1:9090/api/v1/targets
curl --fail http://127.0.0.1:8080/api/stats
```

The `node`, `k3s-apiserver`, `k3s-cadvisor`, and `kube-state-metrics` targets should be up. An empty or failing API response requires checking the service logs and Prometheus targets.

## 5. Open Grafana over Tailscale

```bash
docker compose exec tailscale tailscale status --json
docker compose exec tailscale tailscale serve status
```

Use the hostname from `Self.DNSName` (without its trailing dot) in `GF_SERVER_ROOT`. If it differs from your initial value, update `.env` and run:

```bash
docker compose up -d --force-recreate grafana
```

Open that HTTPS URL from an authorized tailnet device, set a strong Grafana admin password, and test the provisioned `Prometheus` datasource. In Explore, query `up`.

Grafana shares Tailscale's network namespace. Tailscale Serve forwards to `127.0.0.1:3000`; Grafana reaches Prometheus through `host.docker.internal:9090`. Keep `extra_hosts` on the Tailscale service and do not override `localhost`.

## 6. Publish the stats API

In Cloudflare, configure the tunnel's public hostname with HTTP origin **`http://stats-api:8080`**. Allow exactly `/api/stats`, `/api/stats/current`, `/api/stats/history`, and `/api/stats/services`, rejecting other paths. A regex path allowlist is `^/api/stats(/(current|history|services))?$` (match the URL path, not the query string; permit history's `range` parameter). Do not broadly allow `/api/*`. Configure edge rate limiting and restrict `STATS_NAMESPACE_REGEX` before publishing workload names.

```bash
curl --fail 'https://YOUR_STATS_HOSTNAME/api/stats/current'
curl --fail 'https://YOUR_STATS_HOSTNAME/api/stats/history?range=12h'
curl --fail 'https://YOUR_STATS_HOSTNAME/api/stats/services'
curl --fail 'https://YOUR_STATS_HOSTNAME/api/stats' # legacy compatibility
```

Each route/range has an independent 30-second cache and refresh slot; a slow legacy or service refresh does not block current/history widgets. The shared application limiter remains 2 requests/second, with a burst of 6 to accommodate two simultaneous three-widget loads. Cache hits and invalid requests count; use edge protection as well.

A cold three-widget load uses **19 upstream requests**: 7 current instant, 3 history range, and 9 services (6 instant + 3 daily range). Legacy remains 13; cache hits use none. Services adds `availabilityDays` to every visible Deployment: 30 completed **UTC** days, oldest first, excluding today. Every day has nullable `availabilityPercent`, `activeSamples`, `scaledToZeroSamples`, `observedSamples`, `expectedSamples` (1440 minute positions), `coveragePercent`, and `partial`. Active availability excludes scaled-to-zero and unknown positions. Coverage counts active plus observed zero-desired positions over 1440; partial or absent history is never filled as healthy. No frontend is included. See [daily semantics and query cost](stats-api/README.md#daily-availability-services-widget-only) for the payload and exact boundaries.

Current returns `updatedAt`, `rateWindow`, `fresh`, `metrics`, `load` (labeled `load1`/`load5`/`load15` arrays), and top-level nullable `processCount`; there is no `hardware` key, temperature, or fan data. Current `fresh` still checks only the five resource metrics, not load or process-count completeness. `processCount` uses `node_processes_pids` (total current host processes, not runnable processes, cumulative forks, or threads), deduplicated by instance then summed across fresh/up node instances. Missing/stale/failed processes collector data on any selected instance yields null, not a partial count; a genuine zero remains zero. Down/stale exporters are excluded as for resource metrics. See [process-count semantics](stats-api/README.md#process-count-current-widget-only).

Compose enables `--collector.processes` using the existing host `/proc` mount; the API accesses Prometheus only. This adds per-scrape process traversal cost, so monitor node-exporter scrape duration on busy hosts. Deploy both changes with `docker compose up -d --build node-exporter stats-api`, wait for a successful scrape and current-cache expiry, and check `/api/stats/current`. Merely rebuilding stats-api does not enable the collector on an existing exporter.

The three fixed daily range queries cover all namespace-scoped Deployments together, not per Deployment/day, but evaluate 30 days at minute resolution on **every services cache miss**. Compact responses do not imply low Prometheus cost. The existing 5-second upstream timeout and 20-second total refresh deadline still apply; a daily-query failure returns an uncached services-only 503. Historical coverage is independent of the current freshness flags. **Live 30-day query performance has not been verified**; measure query duration, CPU and memory after an operator-approved redeploy. Recording rules or a separate long-lived daily cache would need a follow-up design if this exceeds the host's budget.

Do not expose Prometheus, kube-state-metrics, or Grafana through this tunnel. The API is unauthenticated; use a same-origin website proxy or configure an appropriate CORS policy for browser access. See the [API documentation](stats-api/README.md) for response fields and request limits.

## Maintenance

- **Retention:** Compose sets Prometheus `--storage.tsdb.retention.time=35d` so 30 completed UTC days can fit (the earliest sample is almost 31 days old late in the current day). **Check storage headroom for all series before applying**: actual disk capacity has not been verified. Recreate Prometheus with `docker compose up -d prometheus` to apply the new flag, and rebuild the API with `docker compose up -d --build stats-api`; configuration edits alone do not change running containers. Keep the persistent volume. Previously expired data cannot be recovered; full coverage takes time to accumulate. New workloads and scrape gaps remain partial/unknown, and additional retention-size/external policies can shorten available history.
- **Persistence:** Prometheus, Grafana, and Tailscale use named volumes. `docker compose down -v` deletes them, including metrics, dashboards, and Tailscale identity.
- **Token rotation:** delete and reapply only `secret/prometheus-token`, wait for its token, and repeat the credential export. Verify scrape recovery; expect a brief gap. Re-export the server CA when rotating k3s CAs.
- **Tailscale:** manage the registered node's key expiry separately from the auth key used to register it. Keep the state volume and complete any required device/tag approval.
- **Images:** pin tested image versions or digests to control upgrades. Review Kubernetes compatibility when upgrading kube-state-metrics.
- **Credentials:** restrict environment files, token backups, and Docker access. Docker administrators can inspect container secrets and effectively control the host.

### Regenerate kube-state-metrics manifests

Edit `kube-state-metrics/values.yaml`, then render and apply:

```bash
helm repo add prometheus-community https://prometheus-community.github.io/helm-charts
helm repo update
helm template kube-state-metrics prometheus-community/kube-state-metrics \
  --version 8.6.0 \
  --namespace monitoring \
  --kube-version 1.36.2 \
  --values kube-state-metrics/values.yaml > kube-state-metrics/manifests.yaml
kubectl kustomize .
kubectl apply -k .
```

Use values and Helm rendering rather than hand-editing generated manifests. These resources are managed by Kustomize, not a Helm release; do not install a second Helm-managed copy over them.
