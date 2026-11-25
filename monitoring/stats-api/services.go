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

// Only the services widget uses this shape; legacy Deployment JSON is unchanged.
type serviceDeployment struct {
	deployment
	MemoryWorkingSetBytes *float64          `json:"memoryWorkingSetBytes"`
	AvailabilityDays      []availabilityDay `json:"availabilityDays"`
}

func (a *api) deploymentMemory(ctx context.Context, now time.Time) (map[string]*float64, error) {
	ns := `namespace=~` + strconv.Quote(a.namespaces)
	cadvisor := ` and on(instance) ((up{job="k3s-cadvisor"} == 1) and (timestamp(up{job="k3s-cadvisor"}) > time() - 90))`
	owners := ` and on(instance) ((up{job="kube-state-metrics"} == 1) and (timestamp(up{job="kube-state-metrics"}) > time() - 90))`
	// Deduplicate scrape copies of each container before summing pods.
	memory := `sum by(namespace,pod) (max by(namespace,pod,container) (container_memory_working_set_bytes{job="k3s-cadvisor",` + ns + `,namespace!="",pod!="",container!="",container!="POD"}` + cadvisor + `))`
	podOwner := `max by(namespace,pod,replicaset) (label_replace((kube_pod_owner{job="kube-state-metrics",` + ns + `,namespace!="",pod!="",owner_name!="",owner_kind="ReplicaSet",owner_is_controller="true"} == 1)` + owners + `, "replicaset", "$1", "owner_name", "(.+)"))`
	rsOwner := `max by(namespace,replicaset,deployment) (label_replace((kube_replicaset_owner{job="kube-state-metrics",` + ns + `,namespace!="",replicaset!="",owner_name!="",owner_kind="Deployment",owner_is_controller="true"} == 1)` + owners + `, "deployment", "$1", "owner_name", "(.+)"))`
	// Drop ambiguous ownership rather than multiplying memory or causing many-to-many joins.
	podOwner = `(` + podOwner + `) and on(namespace,pod) (count by(namespace,pod) (` + podOwner + `) == 1)`
	rsOwner = `(` + rsOwner + `) and on(namespace,replicaset) (count by(namespace,replicaset) (` + rsOwner + `) == 1)`
	query := `sum by(namespace,deployment) ((` + memory + `) * on(namespace,pod) group_left(replicaset) (` + podOwner + `) * on(namespace,replicaset) group_left(deployment) (` + rsOwner + `))`
	series, err := a.prom.query_single(ctx, query, now)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*float64)
	for _, s := range series {
		out[s.Metric["namespace"]+"/"+s.Metric["deployment"]] = number(s.Value)
	}
	return out, nil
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
