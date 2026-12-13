package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestLoadReadings(t *testing.T) {
	for _, empty := range []bool{false, true} {
		t.Run(fmt.Sprint(empty), func(t *testing.T) {
			a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query().Get("query")
				if !strings.Contains(q, "node_load1|") {
					fmt.Fprint(w, `{"status":"success","data":{"result":[{"value":[0,"42"]}]}}`)
					return
				}
				for _, part := range []string{`job="node"`, `and on(instance)`, `up{job="node"} == 1`, `timestamp(up{job="node"}) > time() - 90`, `node_load1|node_load5|node_load15`, `__name__=~"node_load1|node_load5|node_load15"`} {
					if !strings.Contains(q, part) {
						t.Error("missing load query constraint", part, q)
					}
				}
				if empty { // Missing collectors or a down/stale exporter: the gated query is empty.
					fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
					return
				}
				// Unexpected temperature and fan series must be ignored, even if returned upstream.
				fmt.Fprint(w, `{"status":"success","data":{"result":[
					{"metric":{"__name__":"node_load1","instance":"host:9100"},"value":[0,"1.5"]},
					{"metric":{"__name__":"node_load5","instance":"host:9100"},"value":[0,"NaN"]},
					{"metric":{"__name__":"node_load15","instance":"host:9100"},"value":[0,"0"]},
					{"metric":{"__name__":"node_hwmon_temp_celsius","instance":"host:9100","chip":"nvme","sensor":"temp1"},"value":[0,"43"]},
					{"metric":{"__name__":"node_hwmon_temp_celsius","instance":"host:9100","chip":"board","sensor":"temp2"},"value":[0,"+Inf"]},
					{"metric":{"__name__":"node_thermal_zone_temp","instance":"host:9100","type":"acpitz","zone":"0"},"value":[0,"39"]},
					{"metric":{"__name__":"node_hwmon_fan_rpm","instance":"host:9100","chip":"board","sensor":"fan1"},"value":[0,"900"]},
					{"metric":{"__name__":"node_hwmon_fan_rpm","instance":"host:9100","chip":"board","sensor":"fan2"},"value":[0,"-Inf"]}
				]}}`)
			})
			w := request(a, "/api/stats/current")
			var body struct {
				Load  map[string][]loadReading
				Fresh bool
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil {
				t.Fatal(w.Code, w.Body.String())
			}
			if !body.Fresh || len(body.Load) != 3 || strings.Contains(w.Body.String(), `"hardware"`) {
				t.Fatal("optional load must not change five-metric freshness or expose hardware", body)
			}
			for _, key := range []string{"load1", "load5", "load15"} {
				if _, ok := body.Load[key]; !ok {
					t.Fatal("missing hardware field", key, body)
				}
			}
			for _, key := range []string{"temperatures", "fans"} {
				if _, ok := body.Load[key]; ok {
					t.Fatal("removed hardware field must not be exposed", key, body)
				}
			}
			if empty {
				for _, rows := range body.Load {
					if rows == nil || len(rows) != 0 {
						t.Fatal("missing readings must be empty arrays", body)
					}
				}
				return
			}
			h := body.Load
			if len(h["load1"]) != 1 || len(h["load5"]) != 1 || len(h["load15"]) != 1 {
				t.Fatal(h)
			}
			if *h["load1"][0].Value != 1.5 || h["load5"][0].Value != nil || *h["load15"][0].Value != 0 {
				t.Fatal("lost missing/nonfinite/zero distinction", h)
			}
			load := h["load1"][0]
			if load.Metric != "node_load1" || load.Labels["instance"] != "host:9100" || len(load.Labels) != 1 {
				t.Fatal("lost load identity or exposed metric name as a label", h)
			}
		})
	}
}

func TestDeploymentWorkingSet(t *testing.T) {
	for _, state := range []string{"present", "zero", "missing-ownership", "stale-cadvisor", "stale-owners", "NaN", "+Inf", "-Inf"} {
		t.Run(state, func(t *testing.T) {
			t.Setenv("NAMESPACE_REGEX", "apps|media")
			a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query().Get("query")
				rows := []map[string]any{}
				add := func(ns, name, value string) {
					rows = append(rows, map[string]any{"metric": map[string]string{"namespace": ns, "deployment": name}, "value": []any{0, value}})
				}
				switch {
				case strings.Contains(q, "container_memory_working_set_bytes"):
					// Lock down the PromQL invariants: dedup scrape copies before pod sums,
					// then allow only unique controller owners on namespace-qualified keys.
					for _, part := range []string{
						`sum by(namespace,pod) (max by(namespace,pod,container)`,
						`container!="",container!="POD"`, `pod!=""`,
						`* on(namespace,pod) group_left(replicaset)`,
						`* on(namespace,replicaset) group_left(deployment)`,
						`max by(namespace,pod,replicaset)`, `max by(namespace,replicaset,deployment)`,
						`count by(namespace,pod)`, `count by(namespace,replicaset)`, `== 1`,
						`owner_kind="ReplicaSet",owner_is_controller="true"`,
						`owner_kind="Deployment",owner_is_controller="true"`,
						`sum by(namespace,deployment)`,
					} {
						if !strings.Contains(q, part) {
							t.Error("missing memory query constraint", part, q)
						}
					}
					if strings.Contains(q, "rss") || strings.Count(q, `namespace=~"apps|media"`) != 5 {
						t.Error("incorrect source or namespace scope", q)
					}
					for _, job := range []string{"k3s-cadvisor", "kube-state-metrics"} {
						if !strings.Contains(q, `up{job="`+job+`"} == 1`) || !strings.Contains(q, `timestamp(up{job="`+job+`"}) > time() - 90`) {
							t.Error("missing per-source freshness gate", q)
						}
					}
					if state == "present" {
						// Representative query output: apps/web has two containers (100+50)
						// in one pod and another pod (200), even across rollout ReplicaSets.
						// Duplicate scrape/owner copies must not increase the 350 total.
						add("apps", "web", "350")
						add("media", "web", "25") // Same Deployment name, different namespace.
						add("apps", "orphan-not-in-inventory", "999")
					} else if state == "zero" {
						add("apps", "web", "0")
					} else if state == "NaN" || state == "+Inf" || state == "-Inf" {
						add("apps", "web", state)
					}
				case strings.HasPrefix(q, "max((up"):
					if state != "stale-owners" {
						rows = append(rows, map[string]any{"value": []any{0, "1"}})
					}
				case strings.Contains(q, "kube_deployment_"):
					add("apps", "web", "2")
					add("media", "web", "1")
					add("apps", "no-owner", "1")
				}
				json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"result": rows}})
			})
			w := request(a, "/api/stats/services")
			var body struct {
				Deployments map[string][]serviceDeployment
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil {
				t.Fatal(w.Code, w.Body.String())
			}
			if len(body.Deployments["apps"]) != 2 || len(body.Deployments["media"]) != 1 {
				t.Fatal("memory must not add inventory", body)
			}
			for ns, rows := range body.Deployments {
				for _, d := range rows {
					if (state != "present" && state != "zero") || d.Name == "no-owner" || (state == "zero" && ns == "media") {
						if d.MemoryWorkingSetBytes != nil {
							t.Fatal("missing memory must be null", d)
						}
						continue
					}
					want := float64(350)
					if ns == "media" {
						want = 25
					}
					if state == "zero" {
						want = 0
					}
					if d.MemoryWorkingSetBytes == nil || *d.MemoryWorkingSetBytes != want {
						t.Fatal("namespace collision or multiplied memory", ns, d)
					}
				}
			}
			if !strings.Contains(w.Body.String(), `"memoryWorkingSetBytes":null`) {
				t.Fatal("missing memory field omitted", w.Body.String())
			}
		})
	}
}

func TestWidgetAdditionsCannotPoisonLegacy(t *testing.T) {
	for _, failNew := range []bool{false, true} {
		t.Run(fmt.Sprint(failNew), func(t *testing.T) {
			newCalls, legacyCalls := 0, 0
			a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query().Get("query")
				if strings.Contains(q, "node_load1|") || strings.Contains(q, "node_processes_pids") || strings.Contains(q, "container_memory_working_set_bytes") || strings.Contains(q, "[86399s:1m]") {
					newCalls++
					if failNew {
						w.WriteHeader(500)
						return
					}
				} else {
					legacyCalls++
				}
				if strings.Contains(q, "kube_deployment_") && !strings.Contains(q, "container_memory_working_set_bytes") {
					fmt.Fprint(w, `{"status":"success","data":{"result":[{"metric":{"namespace":"apps","deployment":"web"},"value":[0,"1"]}]}}`)
					return
				}
				fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
			})
			before := request(a, "/api/stats").Body.String()
			for _, path := range []string{"/api/stats/current", "/api/stats/services"} {
				w := request(a, path)
				want := 200
				if failNew {
					want = 503
				}
				if w.Code != want {
					t.Fatal(path, w.Code, w.Body.String())
				}
			}
			wantNew := 6 // load, processes, memory, and three daily queries
			if failNew {
				wantNew = 2 // Fail before reaching daily queries.
			}
			if after := request(a, "/api/stats").Body.String(); after != before || strings.Contains(after, "load") || strings.Contains(after, "processCount") || strings.Contains(after, "memoryWorkingSetBytes") || strings.Contains(after, "availabilityDays") || newCalls != wantNew || legacyCalls != 23 {
				t.Fatal("legacy cache/query contract changed", before, after, newCalls, legacyCalls)
			}
			// A cold legacy refresh must not query either new source, even after failures.
			refill(a)
			w := request(a, "/api/stats?range=12h")
			if w.Code != 200 || newCalls != wantNew || legacyCalls != 36 {
				t.Fatal("new source failure leaked into legacy", w.Code, newCalls, legacyCalls)
			}
		})
	}
}
