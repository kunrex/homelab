package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type sample struct {
	Metric map[string]string   `json:"metric"`
	Value  []json.RawMessage   `json:"value"`
	Values [][]json.RawMessage `json:"values"`
}

type prometheus struct {
	base   string
	client *http.Client
}

func (p prometheus) query(ctx context.Context, path string, params url.Values) ([]sample, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.base+path+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	res, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Prometheus HTTP %d", res.StatusCode)
	}
	var body struct {
		Status string `json:"status"`
		Data   struct {
			Result []sample `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&body); err != nil {
		return nil, err
	}
	if body.Status != "success" {
		return nil, errors.New("Prometheus query failed")
	}
	return body.Data.Result, nil
}

func (p prometheus) query_single(ctx context.Context, expression string, end time.Time) ([]sample, error) {
	params := url.Values{"query": {expression}}
	params.Set("time", strconv.FormatInt(end.Unix(), 10))

	return p.query(ctx, "/api/v1/query", params)
}

func (p prometheus) query_range(ctx context.Context, expression string, start, end time.Time, step time.Duration) ([]sample, error) {
	if step <= 0 {
		return nil, fmt.Errorf("step less than 0 while sampling range")
	}

	params := url.Values{"query": {expression}}
	params.Set("start", strconv.FormatFloat(float64(start.UnixNano())/1e9, 'f', 9, 64))
	params.Set("end", strconv.FormatFloat(float64(end.UnixNano())/1e9, 'f', 9, 64))
	params.Set("step", strconv.FormatFloat(step.Seconds(), 'f', 9, 64))

	return p.query(ctx, "/api/v1/query_range", params)
}

func number(pair []json.RawMessage) *float64 {
	if len(pair) != 2 {
		return nil
	}

	var s string
	if json.Unmarshal(pair[1], &s) != nil {
		return nil
	}

	n, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return &n
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}

	return fallback
}

type api struct {
	prom       prometheus
	metrics    map[string]string
	namespaces string
	mu         sync.Mutex
	cache      [2]cached
	refreshing bool
	tokens     float64
	lastToken  time.Time
}

type cached struct {
	until time.Time
	body  []byte
}

type deployment struct {
	Name            string   `json:"name"`
	Desired         *float64 `json:"desiredReplicas"`
	Available       *float64 `json:"availableReplicas"`
	Status          string   `json:"status"`
	Availability    *float64 `json:"availabilityPercent24h"`
	ObservedSamples int      `json:"observedSamples24h"`
}

func newAPI(p prometheus) (*api, error) {
	ns := env("NAMESPACE_REGEX", ".*")
	device := env("NETWORK_DEVICE_REGEX", "(eth|en|eno|ens|enp|wlan|wlp).*")
	for _, pattern := range []string{ns, device} {
		if _, err := regexp.Compile(pattern); err != nil {
			return nil, err
		}
	}

	// failed exporters shouldn't leave the last sample looking like the current one
	node := ` and on(instance) ((up{job="node"} == 1) and (timestamp(up{job="node"}) > time() - 90))`
	disk := `node_filesystem_%s_bytes{job="node",mountpoint=` + strconv.Quote(env("DISK_MOUNTPOINT", "/")) + `,fstype!~"tmpfs|overlay|squashfs|ramfs"}`
	return &api{prom: p, namespaces: ns, tokens: 5, lastToken: time.Now(), metrics: map[string]string{
		"cpuPercent":                    `100 * (1 - avg(rate(node_cpu_seconds_total{job="node",mode="idle"}[5m])` + node + `))`,
		"memoryPercent":                 `100 * (1 - sum(node_memory_MemAvailable_bytes{job="node"}` + node + `) / sum(node_memory_MemTotal_bytes{job="node"}` + node + `))`,
		"diskPercent":                   `100 * (1 - sum(` + fmt.Sprintf(disk, "avail") + node + `) / sum(` + fmt.Sprintf(disk, "size") + node + `))`,
		"networkReceiveBytesPerSecond":  `sum(rate(node_network_receive_bytes_total{job="node",device=~` + strconv.Quote(device) + `}[5m])` + node + `)`,
		"networkTransmitBytesPerSecond": `sum(rate(node_network_transmit_bytes_total{job="node",device=~` + strconv.Quote(device) + `}[5m])` + node + `)`,
	}}, nil
}

func (a *api) deployments(ctx context.Context, now time.Time) (map[string][]deployment, bool, error) {
	selector := `{job="kube-state-metrics",namespace=~` + strconv.Quote(a.namespaces) + `}`
	desired := `max by(namespace,deployment) (kube_deployment_spec_replicas` + selector + `)`
	available := `max by(namespace,deployment) (kube_deployment_status_replicas_available` + selector + `)`
	up := `max((up{job="kube-state-metrics"} == 1) and (timestamp(up{job="kube-state-metrics"}) > time() - 90)) == 1`

	// once a minute, this is just how many replicas are up
	health := `((` + available + ` >= bool ` + desired + `) and (` + desired + ` > 0)) and on() (` + up + `)`
	queries := []string{desired, available, `100 * avg_over_time((` + health + `)[24h:1m])`, `count_over_time((` + health + `)[24h:1m])`, up}
	results := make([][]sample, len(queries))
	for i, q := range queries {
		var err error
		results[i], err = a.prom.query_single(ctx, q, now)
		if err != nil {
			return nil, false, err
		}
	}

	key := func(s sample) string { return s.Metric["namespace"] + "/" + s.Metric["deployment"] }
	lookup := func(series []sample) map[string]*float64 {
		m := make(map[string]*float64)
		for _, s := range series {
			m[key(s)] = number(s.Value)
		}
		return m
	}

	av, uptime, observed := lookup(results[1]), lookup(results[2]), lookup(results[3])
	fresh := len(results[4]) > 0 && number(results[4][0].Value) != nil && *number(results[4][0].Value) == 1
	out := make(map[string][]deployment)
	for _, s := range results[0] {
		k := key(s)
		d := deployment{Name: s.Metric["deployment"], Desired: number(s.Value), Available: av[k], Status: "unknown", Availability: uptime[k]}
		if n := observed[k]; n != nil {
			d.ObservedSamples = int(*n)
		}
		if fresh && d.Desired != nil && d.Available != nil {
			switch {
			case *d.Desired == 0:
				d.Status = "scaled-to-zero"
			case *d.Available >= *d.Desired:
				d.Status = "healthy"
			case *d.Available == 0:
				d.Status = "down"
			default:
				d.Status = "degraded"
			}
		} else {
			d.Desired = nil
			d.Available = nil
		}
		out[s.Metric["namespace"]] = append(out[s.Metric["namespace"]], d)
	}

	return out, fresh, nil
}

func historyRange(s string) (time.Duration, error) {
	switch s {
	case "", "1h":
		return time.Hour, nil
	case "12h":
		return 12 * time.Hour, nil
	default:
		return 0, errors.New("range must be 1h or 12h")
	}
}

// two requests/second and burst of 5
func (a *api) allow(now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tokens = math.Min(5, a.tokens+now.Sub(a.lastToken).Seconds()*2)
	a.lastToken = now
	if a.tokens < 1 {
		return false
	}
	a.tokens--
	return true
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.allow(time.Now()) {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
		return
	}

	if r.URL.Path != "/api/stats" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", 405)
		return
	}

	span, err := historyRange(r.URL.Query().Get("range"))
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}

	slot := 0
	if span == 12*time.Hour {
		slot = 1
	}

	a.mu.Lock()
	if c := a.cache[slot]; time.Now().Before(c.until) {
		a.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(max(0, int(time.Until(c.until).Seconds()))))
		w.Write(c.body)
		return
	}

	// dont queue requests behind a slow refresh
	if a.refreshing {
		a.mu.Unlock()
		w.Header().Set("Retry-After", "1")
		http.Error(w, "metrics refresh in progress", http.StatusServiceUnavailable)
		return
	}
	a.refreshing = true
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.refreshing = false
		a.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "application/json")
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	now := time.Now().UTC().Truncate(time.Second)
	payload := map[string]any{"updatedAt": now, "rateWindow": "5m"}
	fail := func(err error) {
		log.Printf("stats query: %v", err)
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, `{"error":"metrics temporarily unavailable"}`, http.StatusServiceUnavailable)
	}

	metrics := make(map[string]*float64)
	for name, q := range a.metrics {
		series, err := a.prom.query_single(ctx, q, now)
		if err != nil {
			fail(err)
			return
		}
		metrics[name] = nil
		if len(series) > 0 {
			metrics[name] = number(series[0].Value)
		}
	}

	deployments, deploymentFresh, err := a.deployments(ctx, now)
	if err != nil {
		fail(err)
		return
	}

	payload["metrics"] = metrics
	payload["deployments"] = deployments
	payload["deploymentDataFresh"] = deploymentFresh
	payload["fresh"] = allPresent(metrics) && deploymentFresh

	step := span / 59
	start := now.Add(-span)
	timestamps := make([]int64, 60)
	for i := range timestamps {
		timestamps[i] = start.Add(time.Duration(i) * step).UnixMilli()
	}

	historyMetrics := make(map[string][]*float64)
	for _, name := range []string{"cpuPercent", "networkReceiveBytesPerSecond", "networkTransmitBytesPerSecond"} {
		series, err := a.prom.query_range(ctx, a.metrics[name], start, now, step)
		if err != nil {
			fail(err)
			return
		}
		values := make([]*float64, 60)
		if len(series) > 0 {
			for _, pair := range series[0].Values {
				if len(pair) != 2 {
					continue
				}
				var ts float64
				if json.Unmarshal(pair[0], &ts) != nil {
					continue
				}
				i := int(math.Round((ts - float64(start.UnixNano())/1e9) / step.Seconds()))
				if i >= 0 && i < 60 {
					values[i] = number(pair)
				}
			}
		}
		historyMetrics[name] = values
	}

	payload["history"] = map[string]any{
		"timestamps":  timestamps,
		"metrics":     historyMetrics,
		"stepSeconds": step.Seconds(),
	}

	body, err := json.Marshal(payload)
	if err != nil {
		fail(err)
		return
	}

	a.mu.Lock()
	a.cache[slot] = cached{until: time.Now().Add(30 * time.Second), body: body}
	a.mu.Unlock()

	w.Header().Set("Cache-Control", "public, max-age=30")
	w.Write(body)
}

func allPresent(metrics map[string]*float64) bool {
	for _, v := range metrics {
		if v == nil {
			return false
		}
	}
	return true
}

func main() {
	base := strings.TrimRight(env("PROMETHEUS_URL", "http://host.docker.internal:9090"), "/")

	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		log.Fatal("invalid PROMETHEUS_URL")
	}

	a, err := newAPI(prometheus{base: base, client: &http.Client{Timeout: 5 * time.Second}})
	if err != nil {
		log.Fatal(err)
	}

	server := &http.Server{Addr: ":8080", Handler: a, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	log.Print("stats API listening on :8080")
	log.Fatal(server.ListenAndServe())
}
