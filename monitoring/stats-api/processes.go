package main

import (
	"context"
	"math"
	"time"
)

func (a *api) processCount(ctx context.Context, now time.Time) (*float64, error) {
	// Select the same fresh/up node instances as other host metrics. A missing
	// or failed processes collector on any selected instance invalidates the total.
	node := `(up{job="node"} == 1) and (timestamp(up{job="node"}) > time() - 90)`
	processes := `(node_processes_pids{job="node"} and (timestamp(node_processes_pids{job="node"}) > time() - 90)) and on(instance) (` + node + `) and on(instance) ((node_scrape_collector_success{job="node",collector="processes"} == 1) and (timestamp(node_scrape_collector_success{job="node",collector="processes"}) > time() - 90))`
	query := `max by(instance) (` + processes + `) unless on() (count((` + node + `) unless on(instance) (` + processes + `)) > 0)`
	series, err := a.prom.query_single(ctx, query, now)
	if err != nil || len(series) == 0 {
		return nil, err
	}
	total := float64(0)
	for _, s := range series {
		n := number(s.Value)
		if n == nil || *n < 0 || math.Trunc(*n) != *n {
			return nil, nil
		}
		total += *n
	}
	if math.IsInf(total, 0) {
		return nil, nil
	}
	return &total, nil
}
