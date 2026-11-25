package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestNewSourceFailureIsolation(t *testing.T) {
	for _, source := range []string{"node_load1|", "container_memory_working_set_bytes"} {
		t.Run(source, func(t *testing.T) {
			failures := 0
			a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Query().Get("query"), source) {
					failures++
					w.WriteHeader(500)
					return
				}
				fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
			})
			failedSlot := 2
			if source == "container_memory_working_set_bytes" {
				failedSlot = 5
			}
			for pass := 0; pass < 2; pass++ {
				refill(a)
				for slot, path := range routePaths {
					w := request(a, path)
					want := 200
					if slot == failedSlot {
						want = 503
						if a.cache[slot].body != nil || a.refreshing[slot] || w.Header().Get("Cache-Control") != "no-store" {
							t.Fatal("partial/error response cached or refresh not released", path)
						}
					}
					if w.Code != want {
						t.Fatal(path, w.Code, w.Body.String())
					}
				}
			}
			if failures != 2 {
				t.Fatal("new queries leaked across routes or errors were cached", failures)
			}
		})
	}
}
