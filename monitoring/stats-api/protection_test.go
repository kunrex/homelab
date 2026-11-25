package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRoutes(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/api/stats?range=24h", 400},
		{"GET", "/api/stats?range=6h", 400},
		{"POST", "/api/stats", 405},
		{"GET", "/other", 404},
		{"GET", "/api/summary", 404},
		{"GET", "/api/history", 404},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
				t.Error("invalid request reached Prometheus")
			})
			w := httptest.NewRecorder()
			a.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			if w.Code != tc.status || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal(w.Code, w.Header())
			}
		})
	}
}

func TestTokenBucket(t *testing.T) {
	now := time.Now()
	a := &api{tokens: requestBurst, lastToken: now}
	for i := 0; i < requestBurst; i++ {
		if !a.allow(now) {
			t.Fatal("burst rejected")
		}
	}
	if a.allow(now) || a.allow(now.Add(499*time.Millisecond)) {
		t.Fatal("excess request allowed")
	}
	if !a.allow(now.Add(500 * time.Millisecond)) {
		t.Fatal("token did not refill at two per second")
	}
	// Idle time must never grow the burst beyond its configured cap.
	later := now.Add(time.Hour)
	for i := 0; i < requestBurst; i++ {
		if !a.allow(later) {
			t.Fatal("refilled burst rejected")
		}
	}
	if a.allow(later) {
		t.Fatal("burst grew beyond its cap")
	}
}

func TestRateLimitIncludesCacheHits(t *testing.T) {
	a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("cached request reached Prometheus")
	})
	a.cache[0] = cached{until: time.Now().Add(time.Minute), body: []byte(`{}`)}
	for i := 0; i < requestBurst+1; i++ {
		r := httptest.NewRequest("GET", "/api/stats", nil)
		// Spoofed client headers must not create a fresh limiter.
		r.Header.Set("CF-Connecting-IP", fmt.Sprintf("192.0.2.%d", i))
		r.Header.Set("X-Forwarded-For", fmt.Sprintf("192.0.2.%d", i))
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if i < requestBurst {
			if w.Code != 200 {
				t.Fatal(w.Code)
			}
		} else if w.Code != 429 || w.Header().Get("Retry-After") != "1" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("expected uncached 429 with retry guidance", w.Code, w.Header())
		}
	}
}

func TestRefreshConcurrency(t *testing.T) {
	entered, unblock := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(unblock) })
	defer release()
	var first sync.Once
	var calls atomic.Int32
	a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		first.Do(func() { close(entered); <-unblock })
		fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
	})
	a.cache[0] = cached{until: time.Now().Add(time.Minute), body: []byte(`{"cached":true}`)}
	done := make(chan int, 1)
	go func() {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("GET", "/api/stats?range=12h", nil))
		done <- w.Code
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("refresh never started")
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("GET", "/api/stats?range=12h", nil))
	if w.Code != 503 || w.Header().Get("Retry-After") != "1" || w.Header().Get("Cache-Control") != "no-store" || calls.Load() != 1 {
		t.Fatal("busy refresh was not rejected immediately", w.Code, calls.Load())
	}
	// An independent cached range remains available during the refresh.
	w = httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("GET", "/api/stats", nil))
	if w.Code != 200 || w.Body.String() != `{"cached":true}` {
		t.Fatal(w.Code, w.Body.String())
	}
	release()
	select {
	case code := <-done:
		if code != 200 {
			t.Fatal(code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("refresh did not complete")
	}
	if a.refreshing[1] || calls.Load() != 13 {
		t.Fatal("refresh slot not released", calls.Load())
	}
}
