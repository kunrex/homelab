package main

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"time"
)

const dailySamples = 1440

type availabilityDay struct {
	Date                string   `json:"date"`
	AvailabilityPercent *float64 `json:"availabilityPercent"`
	ActiveSamples       int      `json:"activeSamples"`
	ScaledToZeroSamples int      `json:"scaledToZeroSamples"`
	ObservedSamples     int      `json:"observedSamples"`
	ExpectedSamples     int      `json:"expectedSamples"`
	CoveragePercent     float64  `json:"coveragePercent"`
	Partial             bool     `json:"partial"`
}

// dailyAvailability returns only historical observations, never inventory. Callers
// attach them to current Deployments. A zero desired count is observed but is not
// an active readiness sample; missing available replicas are unknown, not down.
func (a *api) dailyAvailability(ctx context.Context, now time.Time) (map[string][]availabilityDay, error) {
	end := now.UTC().Truncate(24 * time.Hour) // Today's midnight is excluded.
	start := end.AddDate(0, 0, -30)
	first := start.Add(24*time.Hour - time.Minute)
	last := end.Add(-time.Minute)

	selector := `{job="kube-state-metrics",namespace=~` + strconv.Quote(a.namespaces) + `}`
	up := ` and on(instance) ((up{job="kube-state-metrics"} == 1) and (timestamp(up{job="kube-state-metrics"}) > time() - 90))`
	// Filter invalid counts before bool comparison (NaN must not become down),
	// and gate each scrape copy before deduplicating by namespace/Deployment.
	desired := `max by(namespace,deployment) (((kube_deployment_spec_replicas` + selector + ` >= 0) < +Inf)` + up + `)`
	available := `max by(namespace,deployment) (((kube_deployment_status_replicas_available` + selector + ` >= 0) < +Inf)` + up + `)`
	health := `(` + available + ` >= bool ` + desired + `) and (` + desired + ` > 0)`
	zero := desired + ` == 0`
	// Subqueries align independently to UTC minute boundaries. At 23:59 UTC,
	// 86399s includes 00:00..23:59 (1440 positions), never the previous day's
	// 23:59, even with an inclusive subquery lower bound. No adjacent-day overlap.
	queries := []string{
		`100 * avg_over_time((` + health + `)[86399s:1m])`,
		`count_over_time((` + health + `)[86399s:1m])`,
		`count_over_time((` + zero + `)[86399s:1m])`,
	}
	results := make([]map[string][]*float64, len(queries))
	for i, q := range queries {
		series, err := a.prom.query_range(ctx, q, first, last, 24*time.Hour)
		if err != nil {
			return nil, err
		}
		results[i] = make(map[string][]*float64)
		for _, s := range series {
			key := s.Metric["namespace"] + "/" + s.Metric["deployment"]
			values := make([]*float64, 30)
			for _, pair := range s.Values {
				if len(pair) != 2 {
					continue
				}
				var ts float64
				if json.Unmarshal(pair[0], &ts) != nil || math.IsNaN(ts) || math.IsInf(ts, 0) {
					continue
				}
				day := (ts - float64(first.Unix())) / 86400
				if day < 0 || day >= 30 || day != math.Trunc(day) {
					continue
				}
				values[int(day)] = number(pair)
			}
			results[i][key] = values
		}
	}

	out := make(map[string][]availabilityDay)
	for _, result := range results {
		for key := range result {
			if _, exists := out[key]; exists {
				continue
			}
			bars := emptyAvailabilityDays(now)
			for i := range bars {
				value := func(query int) *float64 {
					if values := results[query][key]; len(values) == 30 {
						return values[i]
					}
					return nil
				}
				b := &bars[i]
				b.ActiveSamples = dailyCount(value(1))
				b.ScaledToZeroSamples = dailyCount(value(2))
				if b.ActiveSamples+b.ScaledToZeroSamples > dailySamples {
					// Inconsistent upstream counts are unknown, never clamped to full coverage.
					b.ActiveSamples, b.ScaledToZeroSamples = 0, 0
				}
				b.ObservedSamples = b.ActiveSamples + b.ScaledToZeroSamples
				b.CoveragePercent = 100 * float64(b.ObservedSamples) / dailySamples
				b.Partial = b.ObservedSamples < dailySamples
				if percent := value(0); b.ActiveSamples > 0 && percent != nil && *percent >= 0 && *percent <= 100 {
					b.AvailabilityPercent = percent
				}
			}
			out[key] = bars
		}
	}
	return out, nil
}

func dailyCount(n *float64) int {
	if n == nil || *n < 0 || *n > dailySamples || *n != math.Trunc(*n) {
		return 0
	}
	return int(*n)
}

func emptyAvailabilityDays(now time.Time) []availabilityDay {
	start := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -30)
	bars := make([]availabilityDay, 30)
	for i := range bars {
		bars[i] = availabilityDay{Date: start.AddDate(0, 0, i).Format("2006-01-02"), ExpectedSamples: dailySamples, Partial: true}
	}
	return bars
}
