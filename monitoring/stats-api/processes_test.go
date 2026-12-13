package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestProcessCount(t *testing.T) {
	for _, tc := range []struct {
		name, rows, want string
	}{
		{"positive", `{"metric":{"instance":"a"},"value":[0,"123"]}`, "123"},
		{"zero", `{"value":[0,"0"]}`, "0"},
		{"multiple instances", `{"metric":{"instance":"a"},"value":[0,"123"]},{"metric":{"instance":"b"},"value":[0,"7"]}`, "130"},
		{"missing", "", "null"},
		{"stale exporter", "", "null"},
		{"failed collector", "", "null"},
		{"missing collector", "", "null"},
		{"stale collector", "", "null"},
		{"negative", `{"value":[0,"-1"]}`, "null"},
		{"fractional", `{"value":[0,"1.5"]}`, "null"},
		{"nan", `{"value":[0,"NaN"]}`, "null"},
		{"infinity", `{"value":[0,"+Inf"]}`, "null"},
		{"negative infinity", `{"value":[0,"-Inf"]}`, "null"},
		{"malformed", `{"value":[0,"bad"]}`, "null"},
		{"missing value", `{"value":[]}`, "null"},
		{"numeric not string", `{"value":[0,123]}`, "null"},
		{"invalid instance", `{"value":[0,"2"]},{"value":[0,"-1"]}`, "null"},
		{"overflow", `{"value":[0,"1e308"]},{"value":[0,"1e308"]}`, "null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				q := r.URL.Query().Get("query")
				if !strings.Contains(q, "node_processes_pids") {
					fmt.Fprint(w, `{"status":"success","data":{"result":[{"value":[0,"42"]}]}}`)
					return
				}
				for _, part := range []string{
					`max by(instance)`, `node_processes_pids{job="node"}`,
					`up{job="node"} == 1`, `timestamp(up{job="node"}) > time() - 90`,
					`node_scrape_collector_success{job="node",collector="processes"} == 1`,
					`timestamp(node_scrape_collector_success{job="node",collector="processes"}) > time() - 90`,
					`timestamp(node_processes_pids{job="node"}) > time() - 90`,
					`and on(instance)`, `unless on() (count(`, `unless on(instance)`,
				} {
					if !strings.Contains(q, part) {
						t.Error("missing process query constraint", part, q)
					}
				}
				for _, forbidden := range []string{"node_procs_running", "node_forks_total", "threads", "or vector(0)"} {
					if strings.Contains(q, forbidden) {
						t.Error("incorrect process source/fallback", q)
					}
				}
				fmt.Fprintf(w, `{"status":"success","data":{"result":[%s]}}`, tc.rows)
			})
			w := request(a, "/api/stats/current")
			var body map[string]json.RawMessage
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil || string(body["processCount"]) != tc.want || string(body["fresh"]) != "true" || calls != 7 {
				t.Fatal(w.Code, w.Body.String(), calls)
			}
			if cached := request(a, "/api/stats/current"); cached.Body.String() != w.Body.String() || calls != 7 {
				t.Fatal("process count cache missed", calls)
			}
		})
	}
}
