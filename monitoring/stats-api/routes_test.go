package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var routePaths = []string{
	"/api/stats", "/api/stats?range=12h", "/api/stats/current",
	"/api/stats/history", "/api/stats/history?range=12h", "/api/stats/services",
}

func request(a *api, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func refill(a *api) {
	a.mu.Lock()
	a.tokens = requestBurst
	a.mu.Unlock()
}

func TestSimultaneousColdRoutes(t *testing.T) {
	entered, unblock := make(chan struct{}, 6), make(chan struct{})
	release := sync.OnceFunc(func() { close(unblock) })
	defer release()
	var calls atomic.Int32
	a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case entered <- struct{}{}:
		default:
		}
		<-unblock
		fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
	})
	done := make(chan *httptest.ResponseRecorder, 6)
	// Start legacy first and leave it blocked while every other cold route starts.
	for _, path := range routePaths {
		go func() { done <- request(a, path) }()
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s blocked by another refresh or the limiter", path)
		}
	}
	// Same-slot duplicates still fail fast, rather than queuing upstream work.
	refill(a)
	for _, path := range routePaths {
		w := request(a, path)
		if w.Code != 503 || w.Header().Get("Retry-After") != "1" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d %v", path, w.Code, w.Header())
		}
	}
	if calls.Load() != 6 {
		t.Fatal("duplicate refreshes reached upstream", calls.Load())
	}
	release()
	for range routePaths {
		select {
		case w := <-done:
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
		case <-time.After(2 * time.Second):
			t.Fatal("refresh did not finish")
		}
	}
	if calls.Load() != 48 { // 13 + 13 + 7 + 3 + 3 + 9
		t.Fatal(calls.Load())
	}
	refill(a)
	for i, path := range routePaths {
		w := request(a, path)
		if w.Code != 200 || string(a.cache[i].body) != w.Body.String() || a.refreshing[i] {
			t.Fatalf("%s: missing independent cache or refresh not released", path)
		}
	}
	if calls.Load() != 48 {
		t.Fatal("cache missed", calls.Load())
	}
}

func TestIndependentPayloadsAndQueries(t *testing.T) {
	for _, tc := range []struct {
		path, kind string
		calls      int
		fields     string
	}{
		{"/api/stats/current", "current", 7, "updatedAt,rateWindow,fresh,metrics,load,processCount"},
		{"/api/stats/history?range=12h", "history", 3, "updatedAt,history"},
		{"/api/stats/services", "services", 9, "updatedAt,fresh,deploymentDataFresh,deployments"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			t.Setenv("NAMESPACE_REGEX", "apps|media")
			calls := 0
			a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				q := r.URL.Query().Get("query")
				switch tc.kind {
				case "current":
					if r.URL.Path != "/api/v1/query" || !strings.Contains(q, `job="node"`) || strings.Contains(q, "kube_") {
						t.Error("unexpected current query", q)
					}
				case "history":
					if r.URL.Path != "/api/v1/query_range" || strings.Contains(q, "memory") || strings.Contains(q, "filesystem") || strings.Contains(q, "kube_") {
						t.Error("unexpected history query", q)
					}
				case "services":
					if (r.URL.Path != "/api/v1/query" && !strings.Contains(q, "[86399s:1m]")) || strings.Contains(q, "node_") || (strings.Contains(q, "kube_deployment_") && !strings.Contains(q, `namespace=~"apps|media"`)) {
						t.Error("unexpected services query", q)
					}
				}
				fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
			})
			w := request(a, tc.path)
			var body map[string]json.RawMessage
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil || calls != tc.calls {
				t.Fatal(w.Code, w.Body.String(), calls)
			}
			fields := strings.Split(tc.fields, ",")
			if len(body) != len(fields) {
				t.Fatal("unexpected payload fields", body)
			}
			for _, field := range fields {
				if body[field] == nil {
					t.Fatal("missing field", field)
				}
			}
		})
	}
}

func TestNewHistoryRangeCacheIsolation(t *testing.T) {
	var calls atomic.Int32
	a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/api/v1/query_range" {
			t.Error(r.URL.Path)
		}
		fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
	})
	for _, value := range []string{"1h", "12h", "", "12h"} {
		w := request(a, "/api/stats/history?range="+value)
		var body struct {
			History struct {
				Timestamps  []int64
				StepSeconds float64
			}
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		span, _ := historyRange(value)
		if len(body.History.Timestamps) != 60 || body.History.StepSeconds != (span/59).Seconds() {
			t.Fatal("incorrect cached range", value, body)
		}
	}
	if calls.Load() != 6 {
		t.Fatal("range cache churn", calls.Load())
	}
	// Expiring one range leaves the other untouched.
	a.cache[3].until = time.Now().Add(-time.Second)
	refill(a)
	for _, path := range []string{"/api/stats/history?range=12h", "/api/stats/history"} {
		if w := request(a, path); w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	if calls.Load() != 9 {
		t.Fatal(calls.Load())
	}
}

func TestFailureIsolation(t *testing.T) {
	for _, failing := range []string{"current", "history1h", "history12h", "services"} {
		t.Run(failing, func(t *testing.T) {
			var failures atomic.Int32
			a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				kind := "current"
				if strings.Contains(q.Get("query"), "[86399s:1m]") {
					kind = "services"
				} else if r.URL.Path == "/api/v1/query_range" {
					step, _ := strconv.ParseFloat(q.Get("step"), 64)
					kind = "history1h"
					if step > 100 {
						kind = "history12h"
					}
				} else if strings.Contains(q.Get("query"), "kube-state-metrics") {
					kind = "services"
				}
				if kind == failing {
					failures.Add(1)
					w.WriteHeader(500)
					return
				}
				fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
			})
			paths := []string{"/api/stats/current", "/api/stats/history", "/api/stats/history?range=12h", "/api/stats/services"}
			kinds := []string{"current", "history1h", "history12h", "services"}
			for pass := 0; pass < 2; pass++ {
				refill(a)
				for i, path := range paths {
					w := request(a, path)
					want := 200
					if kinds[i] == failing {
						want = 503
						if w.Header().Get("Cache-Control") != "no-store" {
							t.Fatal("error cached")
						}
					}
					if w.Code != want {
						t.Fatal(path, w.Code, want)
					}
				}
			}
			if failures.Load() != 2 {
				t.Fatal("failure cached or query isolation broken", failures.Load())
			}
		})
	}
}

func TestNewRouteValidation(t *testing.T) {
	for _, path := range []string{
		"/api/stats/current?range=1h", "/api/stats/current?processCount=1", "/api/stats/current?query=up", "/api/stats/services?query=up",
		"/api/stats/history?query=up", "/api/stats/history?range=30d",
		"/api/stats/history?range=1h&range=12h", "/api/stats/history?range=%zz",
		"/api/stats/current?bad=%zz", "/api/stats/services?range=",
	} {
		a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) { t.Error("invalid query reached upstream") })
		w := request(a, path)
		if w.Code != 400 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(path, w.Code, w.Header())
		}
	}
	for _, path := range []string{"/api/stats/current", "/api/stats/history", "/api/stats/services"} {
		a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) { t.Error("invalid method reached upstream") })
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != 405 || w.Header().Get("Allow") != "GET" {
			t.Fatal(path, w.Code)
		}
	}
}

func TestLegacyQueryCompatibility(t *testing.T) {
	a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
	})
	for _, path := range []string{
		"/api/stats", "/api/stats?range=", "/api/stats?range=1h&range=bad",
		"/api/stats?query=up&unknown=x", "/api/stats?bad=%zz",
	} {
		w := request(a, path)
		var body map[string]json.RawMessage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body) != 7 {
			t.Fatal(path, w.Code, w.Body.String())
		}
		for _, key := range []string{"updatedAt", "rateWindow", "fresh", "deploymentDataFresh", "metrics", "history", "deployments"} {
			if body[key] == nil {
				t.Fatal("legacy field missing", key)
			}
		}
	}
}

func TestInvalidRequestsConsumeSharedAllowance(t *testing.T) {
	a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) { t.Error("invalid request reached upstream") })
	for i := 0; i < requestBurst; i++ {
		if w := request(a, "/api/stats/history?range=30d"); w.Code != 400 {
			t.Fatal(w.Code)
		}
	}
	w := request(a, "/api/stats/current")
	if w.Code != 429 || w.Header().Get("Retry-After") != "1" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Header())
	}
}

func TestSharedLimiterAcrossWidgets(t *testing.T) {
	a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) { t.Error("cached request reached upstream") })
	for i := range a.cache {
		a.cache[i] = cached{until: time.Now().Add(time.Minute), body: []byte(`{}`)}
	}
	// Two complete widget loads fit, but a seventh request on any route is limited.
	widgets := []string{"/api/stats/current", "/api/stats/history", "/api/stats/services"}
	for i := 0; i < 6; i++ {
		if w := request(a, widgets[i%3]); w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	w := request(a, "/api/stats")
	if w.Code != 429 || w.Header().Get("Retry-After") != "1" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Header())
	}
}
