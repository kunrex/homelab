package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func mockAPI(t *testing.T, handler http.HandlerFunc) *api {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	a, err := newAPI(prometheus{base: s.URL, client: s.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestRange(t *testing.T) {
	for s, want := range map[string]time.Duration{"": time.Hour, "1h": time.Hour, "12h": 12 * time.Hour} {
		if got, err := historyRange(s); err != nil || got != want {
			t.Errorf("%q: got %v, %v; want %v", s, got, err, want)
		}
	}
	for _, s := range []string{"-1h", "25h", "0s", "59s", "garbage", "24h", "6h", "60m", "1h0m"} {
		if _, err := historyRange(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestNumber(t *testing.T) {
	for _, s := range []string{"NaN", "+Inf", "-Inf", "bad"} {
		if number([]json.RawMessage{json.RawMessage(`0`), json.RawMessage(fmt.Sprintf("%q", s))}) != nil {
			t.Fatal(s)
		}
	}
}

func TestHistoryAndCache(t *testing.T) {
	var calls atomic.Int32
	a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/api/v1/query" {
			fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
			return
		}
		if r.URL.Path != "/api/v1/query_range" {
			t.Error(r.URL.Path)
		}
		q := r.URL.Query()
		var start, step float64
		fmt.Sscan(q.Get("start"), &start)
		fmt.Sscan(q.Get("step"), &step)
		// Include a gap and a NaN; both should serialize as null.
		fmt.Fprintf(w, `{"status":"success","data":{"result":[{"values":[[%.9f,"12"],[%.9f,"NaN"],[%.9f,"34"]]}]}}`, start, start+step, start+59*step)
	})
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("GET", "/api/stats?range=12h", nil))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var body struct {
			Metrics     map[string]*float64
			Deployments map[string][]deployment
			History     struct {
				Timestamps []int64
				Metrics    map[string][]*float64
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Metrics) != 5 || body.Deployments == nil || len(body.History.Metrics) != 3 {
			t.Fatalf("incomplete consolidated response: %+v", body)
		}
		if len(body.History.Timestamps) != 60 || body.History.Timestamps[59]-body.History.Timestamps[0] > int64(12*time.Hour/time.Millisecond) {
			t.Fatal(body.History.Timestamps)
		}
		for name, v := range body.History.Metrics {
			if len(v) != 60 || v[0] == nil || *v[0] != 12 || v[1] != nil || v[2] != nil || v[59] == nil || *v[59] != 34 {
				t.Fatalf("%s: %v", name, v)
			}
		}
	}
	if calls.Load() != 13 {
		t.Fatalf("cache missed: %d calls", calls.Load())
	}
}

func TestSummary(t *testing.T) {
	for _, fresh := range []bool{true, false} {
		t.Run(fmt.Sprint(fresh), func(t *testing.T) {
			a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query().Get("query")
				value := "42"
				labels := `{}`
				if strings.Contains(q, "kube_deployment_") {
					labels = `{"namespace":"apps","deployment":"website"}`
					switch {
					case strings.Contains(q, "avg_over_time"):
						value = "98.5"
					case strings.Contains(q, "count_over_time"):
						value = "120"
					case strings.Contains(q, "replicas_available"):
						value = "1"
					default:
						value = "2"
					}
				} else if strings.HasPrefix(q, "max((up") {
					if !fresh {
						fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
						return
					}
					value = "1"
				}
				fmt.Fprintf(w, `{"status":"success","data":{"result":[{"metric":%s,"value":[0,%q]}]}}`, labels, value)
			})
			w := httptest.NewRecorder()
			a.ServeHTTP(w, httptest.NewRequest("GET", "/api/stats", nil))
			if w.Code != 200 {
				t.Fatal(w.Body.String())
			}
			var body struct {
				Deployments map[string][]deployment
				Fresh       bool
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			d := body.Deployments["apps"][0]
			expected := "unknown"
			if fresh {
				expected = "degraded"
			}
			if body.Fresh != fresh {
				t.Fatalf("fresh = %v, want %v", body.Fresh, fresh)
			}
			if d.Status != expected || d.Availability == nil || *d.Availability != 98.5 || d.ObservedSamples != 120 {
				t.Fatalf("%+v", d)
			}
			if !fresh && (d.Desired != nil || d.Available != nil) {
				t.Fatal("stale replica counts")
			}
		})
	}
}

func TestMissingAndUpstreamErrors(t *testing.T) {
	for _, status := range []int{200, 500} {
		a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
		})
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("GET", "/api/stats", nil))
		if status == 500 {
			if w.Code != 503 {
				t.Fatal(w.Code)
			}
			continue
		}
		var body struct {
			Fresh   bool
			Metrics map[string]*float64
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Fresh {
			t.Fatal("empty metrics are not fresh")
		}
		for _, v := range body.Metrics {
			if v != nil {
				t.Fatal("missing metric must be null")
			}
		}
	}
}

func TestExpiredCache(t *testing.T) {
	var calls atomic.Int32
	a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
	})
	a.cache[0] = cached{until: time.Now().Add(-time.Second), body: []byte(`{}`)}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("GET", "/api/stats?range=1h", nil))
	if calls.Load() != 13 {
		t.Fatal("expired cache served")
	}
	// Each allowed range gets its own slot; alternating ranges cannot churn it.
	for _, path := range []string{"/api/stats?range=12h", "/api/stats?range=1h", "/api/stats?range=12h"} {
		w = httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || calls.Load() != 26 {
			t.Fatal("range caches were not preserved", w.Code, calls.Load())
		}
	}
	if a.cache[0].body == nil || a.cache[1].body == nil {
		t.Fatal("missing range cache")
	}
}

func TestHistoryErrorDoesNotCachePartialResponse(t *testing.T) {
	var rangeCalls atomic.Int32
	a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/query_range" {
			rangeCalls.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
	})
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("GET", "/api/stats", nil))
		if w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("expected uncached error", w.Code)
		}
	}
	if rangeCalls.Load() != 2 || a.cache[0].body != nil || a.refreshing[0] {
		t.Fatal("partial response or error was cached")
	}
}
