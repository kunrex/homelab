# k3s CoreDNS fix: cloudflared DNS failures

## Problem
cloudflared in k3s failed its prechecks with:
`lookup region1.v2.argotunnel.com on 10.43.0.10:53: server misbehaving` (SERVFAIL).
The same image ran fine under Docker.

## Root cause
- The node's `/etc/resolv.conf` points to `127.0.0.53` (systemd-resolved), so k3s gave CoreDNS
  the real upstream from `/run/systemd/resolve/resolv.conf`, which is the router `192.168.1.1`.
- The router's DNS is slow or drops queries. CoreDNS gives up after about 2s and returns SERVFAIL.
- The host still worked because systemd-resolved retries and caches.
- Docker still worked because it swaps a loopback-only resolver for 8.8.8.8.

## Change made
CoreDNS now uses public resolvers instead of the router.

```bash
echo -e "nameserver 1.1.1.1\nnameserver 8.8.8.8" | sudo tee /etc/k3s-resolv.conf
```

`/etc/rancher/k3s/config.yaml` (on every node):
```yaml
kubelet-arg:
  - "resolv-conf=/etc/k3s-resolv.conf"
```

```bash
sudo systemctl restart k3s
kubectl -n kube-system rollout restart deploy coredns
kubectl rollout restart deploy <cloudflared>
```

Verify from a pod: `dig SRV _v2-origintunneld._tcp.argotunnel.com` should return NOERROR in a few ms.

## Optional: resolving LAN hostnames
Pods can no longer resolve names that only the router knows. To forward just the LAN domain
to the router, add a `coredns-custom` ConfigMap. k3s imports `*.server` keys from it.
Replace `lan` with your router's local domain (e.g. `home.arpa`, `local`).

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: coredns-custom
  namespace: kube-system
data:
  lan.server: |
    lan:53 {
      forward . 192.168.1.1
      cache 30
    }
```
```bash
kubectl apply -f coredns-custom.yaml
kubectl -n kube-system rollout restart deploy coredns
```
Lookups for the LAN domain will still be slow while the router's DNS is flaky.
