package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDailyBoundaries(t *testing.T) {
	for _, date := range []string{"2024-03-01T00:00:00Z", "2025-01-01T23:59:59Z", "2024-03-31T01:30:00-07:00"} {
		t.Run(date, func(t *testing.T) {
			now, _ := time.Parse(time.RFC3339, date)
			end := now.UTC().Truncate(24 * time.Hour)
			start := end.AddDate(0, 0, -30)
			calls := 0
			a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				p := r.URL.Query()
				first, _ := strconv.ParseFloat(p.Get("start"), 64)
				last, _ := strconv.ParseFloat(p.Get("end"), 64)
				step, _ := strconv.ParseFloat(p.Get("step"), 64)
				if r.URL.Path != "/api/v1/query_range" || first != float64(start.Add(24*time.Hour-time.Minute).Unix()) || last != float64(end.Add(-time.Minute).Unix()) || step != 86400 {
					t.Error("incorrect daily boundaries", p)
				}
				q := p.Get("query")
				for _, part := range []string{"[86399s:1m]", "and on(instance)", `timestamp(up{job="kube-state-metrics"}) > time() - 90`, ">= 0", "< +Inf", "max by(namespace,deployment)"} {
					if !strings.Contains(q, part) {
						t.Error("missing daily constraint", part, q)
					}
				}
				// Model the subquery's minute-aligned positions, including a
				// lower bound if aligned: exactly 1440, with no overlap.
				previous := int64(0)
				for day := 0; day < 30; day++ {
					eval := int64(first) + int64(day)*86400
					lower := int64(math.Ceil(float64(eval-86399)/60)) * 60
					if (eval-lower)/60+1 != dailySamples || lower != start.AddDate(0, 0, day).Unix() || (day > 0 && lower != previous+60) {
						t.Error("overlap or off-by-one", day, lower, eval)
					}
					previous = eval
				}
				fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
			})
			if _, err := a.dailyAvailability(context.Background(), now); err != nil || calls != 3 {
				t.Fatal(err, calls)
			}
			bars := emptyAvailabilityDays(now)
			if len(bars) != 30 || bars[0].Date != start.Format("2006-01-02") || bars[29].Date != end.AddDate(0, 0, -1).Format("2006-01-02") {
				t.Fatal(bars)
			}
			for i, b := range bars {
				if b.Date != start.AddDate(0, 0, i).Format("2006-01-02") || b.AvailabilityPercent != nil || b.ExpectedSamples != 1440 || b.CoveragePercent != 0 || !b.Partial {
					t.Fatal(i, b)
				}
			}
		})
	}
}

func TestDailyCoverage(t *testing.T) {
	now := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	t.Setenv("NAMESPACE_REGEX", "apps|media")
	a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Query()
		q := p.Get("query")
		if !strings.Contains(q, `namespace=~"apps|media"`) {
			t.Error("namespace selector missing", q)
		}
		first, _ := strconv.ParseFloat(p.Get("start"), 64)
		// Days: complete active, partial mixed, all zero, missing, invalid
		// averages, invalid counts, actual down, and inconsistent total.
		values := []string{"100", "50", "NaN", "NaN", "+Inf", "-Inf", "75", "75", "75", "0", "100"}
		if strings.HasPrefix(q, "count_over_time") {
			values = []string{"1440", "360", "NaN", "NaN", "30", "30", "+Inf", "-1", "1.5", "1440", "1440"}
			if strings.Contains(q, " == 0)") {
				values = []string{"NaN", "360", "1440", "NaN", "NaN", "NaN", "NaN", "NaN", "NaN", "NaN", "1"}
			}
		}
		pairs := make([][]any, 0)
		for i, v := range values {
			pairs = append(pairs, []any{first + float64(i)*86400, v})
		}
		// These malformed/off-grid/out-of-window observations must not fill gaps.
		pairs = append(pairs, []any{first + 11*86400 + 1, "100"}, []any{first - 86400, "100"}, []any{first + 30*86400, "100"}, []any{"bad", "100"}, []any{first})
		rows := []any{
			map[string]any{"metric": map[string]string{"namespace": "apps", "deployment": "web"}, "values": pairs},
			map[string]any{"metric": map[string]string{"namespace": "media", "deployment": "web"}, "values": [][]any{{first, "0"}}},
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"result": rows}})
	})
	daily, err := a.dailyAvailability(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	bars := daily["apps/web"]
	if len(bars) != 30 || len(daily["media/web"]) != 30 || daily["media/web"][0].AvailabilityPercent != nil {
		t.Fatal("namespace isolation or bar count", daily)
	}
	for i, b := range bars {
		wantObserved, wantActive, wantZero := 0, 0, 0
		var wantPercent *float64
		percent := float64(100)
		switch i {
		case 0:
			wantObserved, wantActive, wantPercent = 1440, 1440, &percent
		case 1:
			percent = 50
			wantObserved, wantActive, wantZero, wantPercent = 720, 360, 360, &percent
		case 2:
			wantObserved, wantZero = 1440, 1440
		case 4, 5:
			wantObserved, wantActive = 30, 30
		case 9:
			percent = 0
			wantObserved, wantActive, wantPercent = 1440, 1440, &percent
		}
		if b.ObservedSamples != wantObserved || b.ActiveSamples != wantActive || b.ScaledToZeroSamples != wantZero || b.ExpectedSamples != 1440 || b.CoveragePercent != 100*float64(wantObserved)/1440 || b.Partial != (wantObserved < 1440) {
			t.Fatal(i, b)
		}
		if (b.AvailabilityPercent == nil) != (wantPercent == nil) || (wantPercent != nil && *b.AvailabilityPercent != *wantPercent) {
			t.Fatal("nullable availability", i, b)
		}
	}
}

func TestServicesDailyInventoryAndCache(t *testing.T) {
	calls := 0
	a := mockAPI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		q := r.URL.Query().Get("query")
		switch {
		case strings.Contains(q, "[86399s:1m]"):
			first, _ := strconv.ParseFloat(r.URL.Query().Get("start"), 64)
			// Historical-only Deployments must not create inventory rows.
			fmt.Fprintf(w, `{"status":"success","data":{"result":[{"metric":{"namespace":"apps","deployment":"deleted"},"values":[[%f,"100"]]},{"metric":{"namespace":"apps","deployment":"retained"},"values":[[%f,"100"]]}]}}`, first, first)
		case strings.HasPrefix(q, "max by(namespace,deployment) (kube_deployment_spec_replicas"):
			fmt.Fprint(w, `{"status":"success","data":{"result":[{"metric":{"namespace":"apps","deployment":"new"},"value":[0,"1"]},{"metric":{"namespace":"apps","deployment":"retained"},"value":[0,"1"]}]}}`)
		default:
			fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
		}
	})
	for pass := 0; pass < 2; pass++ {
		w := request(a, "/api/stats/services")
		var body struct {
			Deployments map[string][]serviceDeployment
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil || calls != 9 || len(body.Deployments["apps"]) != 2 {
			t.Fatal(w.Code, w.Body.String(), calls)
		}
		retained := body.Deployments["apps"][1]
		if retained.Status != "unknown" || retained.Desired != nil || retained.AvailabilityDays[0].AvailabilityPercent == nil || *retained.AvailabilityDays[0].AvailabilityPercent != 100 {
			t.Fatal("current scrape failure erased retained history", retained)
		}
		d := body.Deployments["apps"][0]
		if d.Name != "new" || len(d.AvailabilityDays) != 30 {
			t.Fatal(d)
		}
		for _, b := range d.AvailabilityDays {
			if b.AvailabilityPercent != nil || b.ObservedSamples != 0 || !b.Partial {
				t.Fatal("missing history fabricated", b)
			}
		}
	}
}
