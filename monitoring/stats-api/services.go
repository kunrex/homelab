package main

import (
	"context"
	"strconv"
	"time"
)

type deployment struct {
	Name            string   `json:"name"`
	Desired         *float64 `json:"desiredReplicas"`
	Available       *float64 `json:"availableReplicas"`
	Status          string   `json:"status"`
	Availability    *float64 `json:"availabilityPercent24h"`
	ObservedSamples int      `json:"observedSamples24h"`
}

func (a *api) deployments(ctx context.Context, now time.Time) (map[string][]deployment, bool, error) {
	selector := `{job="kube-state-metrics",namespace=~` + strconv.Quote(a.namespaces) + `}`
	desired := `max by(namespace,deployment) (kube_deployment_spec_replicas` + selector + `)`
	available := `max by(namespace,deployment) (kube_deployment_status_replicas_available` + selector + `)`
	up := `max((up{job="kube-state-metrics"} == 1) and (timestamp(up{job="kube-state-metrics"}) > time() - 90)) == 1`

	// once a minute, this is just how many replicas are up
	health := `((` + available + ` >= bool ` + desired + `) and (` + desired + ` > 0)) and on() (` + up + `)`
	queries := []string{desired, available, `100 * avg_over_time((` + health + `)[24h:1m])`, `count_over_time((` + health + `)[24h:1m])`, up}
	results := make([][]sample, len(queries))
	for i, q := range queries {
		var err error
		results[i], err = a.prom.query_single(ctx, q, now)
		if err != nil {
			return nil, false, err
		}
	}

	key := func(s sample) string { return s.Metric["namespace"] + "/" + s.Metric["deployment"] }
	lookup := func(series []sample) map[string]*float64 {
		m := make(map[string]*float64)
		for _, s := range series {
			m[key(s)] = number(s.Value)
		}
		return m
	}

	av, uptime, observed := lookup(results[1]), lookup(results[2]), lookup(results[3])
	fresh := len(results[4]) > 0 && number(results[4][0].Value) != nil && *number(results[4][0].Value) == 1
	out := make(map[string][]deployment)
	for _, s := range results[0] {
		k := key(s)
		d := deployment{Name: s.Metric["deployment"], Desired: number(s.Value), Available: av[k], Status: "unknown", Availability: uptime[k]}
		if n := observed[k]; n != nil {
			d.ObservedSamples = int(*n)
		}
		if fresh && d.Desired != nil && d.Available != nil {
			switch {
			case *d.Desired == 0:
				d.Status = "scaled-to-zero"
			case *d.Available >= *d.Desired:
				d.Status = "healthy"
			case *d.Available == 0:
				d.Status = "down"
			default:
				d.Status = "degraded"
			}
		} else {
			d.Desired = nil
			d.Available = nil
		}
		out[s.Metric["namespace"]] = append(out[s.Metric["namespace"]], d)
	}

	return out, fresh, nil
}
