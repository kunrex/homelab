package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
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

	// Legacy ranges use slots 0/1, current 2, history ranges 3/4, services 5.
	slot := 0
	switch r.URL.Path {
	case "/api/stats":
	case "/api/stats/current":
		slot = 2
	case "/api/stats/history":
		slot = 3
	case "/api/stats/services":
		slot = 5
	default:
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", 405)
		return
	}

	// Keep legacy URL.Query/Get behavior, including ignored unknown parameters.
	if slot != 0 {
		params, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			http.Error(w, "invalid query", 400)
			return
		}
		for key, values := range params {
			if slot != 3 || key != "range" || len(values) != 1 {
				http.Error(w, "unsupported query parameter", 400)
				return
			}
		}
	}
	span := time.Hour
	if slot == 0 || slot == 3 {
		var err error
		span, err = historyRange(r.URL.Query().Get("range"))
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if span == 12*time.Hour {
			slot++
		}
	}

	a.mu.Lock()
	if c := a.cache[slot]; time.Now().Before(c.until) {
		a.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(max(0, int(time.Until(c.until).Seconds()))))
		w.Write(c.body)
		return
	}

	// Don't queue requests behind a slow refresh of this route/range.
	if a.refreshing[slot] {
		a.mu.Unlock()
		w.Header().Set("Retry-After", "1")
		http.Error(w, "metrics refresh in progress", http.StatusServiceUnavailable)
		return
	}
	a.refreshing[slot] = true
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.refreshing[slot] = false
		a.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "application/json")
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	now := time.Now().UTC().Truncate(time.Second)
	payload := map[string]any{"updatedAt": now}
	fail := func(err error) {
		log.Printf("stats query: %v", err)
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, `{"error":"metrics temporarily unavailable"}`, http.StatusServiceUnavailable)
	}

	fresh := true
	if slot <= 2 {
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
		payload["rateWindow"] = "5m"
		payload["metrics"] = metrics
		fresh = allPresent(metrics)
	}

	if slot == 2 {
		load, err := a.load(ctx, now)
		if err != nil {
			fail(err)
			return
		}
		payload["load"] = load
		processCount, err := a.processCount(ctx, now)
		if err != nil {
			fail(err)
			return
		}
		payload["processCount"] = processCount
	}

	if slot <= 1 || slot == 5 {
		deployments, deploymentFresh, err := a.deployments(ctx, now)
		if err != nil {
			fail(err)
			return
		}
		payload["deployments"] = deployments
		if slot == 5 {
			memory, err := a.deploymentMemory(ctx, now)
			if err != nil {
				fail(err)
				return
			}
			daily, err := a.dailyAvailability(ctx, now)
			if err != nil {
				fail(err)
				return
			}
			services := make(map[string][]serviceDeployment)
			for namespace, rows := range deployments {
				for _, d := range rows {
					var value *float64
					if deploymentFresh {
						value = memory[namespace+"/"+d.Name]
					}
					bars := daily[namespace+"/"+d.Name]
					if bars == nil {
						bars = emptyAvailabilityDays(now)
					}
					services[namespace] = append(services[namespace], serviceDeployment{deployment: d, MemoryWorkingSetBytes: value, AvailabilityDays: bars})
				}
			}
			payload["deployments"] = services
		}
		payload["deploymentDataFresh"] = deploymentFresh
		fresh = fresh && deploymentFresh
	}
	if slot <= 2 || slot == 5 {
		payload["fresh"] = fresh
	}

	if slot <= 1 || slot == 3 || slot == 4 {
		history, err := a.history(ctx, now, span)
		if err != nil {
			fail(err)
			return
		}
		payload["history"] = history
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
