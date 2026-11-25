package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"time"
)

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

	history, err := a.history(ctx, now, span)
	if err != nil {
		fail(err)
		return
	}
	payload["history"] = history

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
