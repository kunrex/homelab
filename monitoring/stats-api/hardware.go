package main

import (
	"context"
	"time"
)

// Keep metric sources separate, even when two collectors describe the same sensor.
type hardwareReading struct {
	Metric string            `json:"metric"`
	Labels map[string]string `json:"labels"`
	Value  *float64          `json:"value"`
}

func (a *api) hardware(ctx context.Context, now time.Time) (map[string][]hardwareReading, error) {
	out := map[string][]hardwareReading{
		"load1": {}, "load5": {}, "load15": {}, "temperatures": {}, "fans": {},
	}
	query := `{job="node",__name__=~"node_load1|node_load5|node_load15|node_hwmon_temp_celsius|node_thermal_zone_temp|node_hwmon_fan_rpm"} and on(instance) ((up{job="node"} == 1) and (timestamp(up{job="node"}) > time() - 90))`
	series, err := a.prom.query_single(ctx, query, now)
	if err != nil {
		return nil, err
	}
	groups := map[string]string{
		"node_load1": "load1", "node_load5": "load5", "node_load15": "load15",
		"node_hwmon_temp_celsius": "temperatures", "node_thermal_zone_temp": "temperatures",
		"node_hwmon_fan_rpm": "fans",
	}
	for _, s := range series {
		metric := s.Metric["__name__"]
		group, ok := groups[metric]
		if !ok {
			continue
		}
		labels := make(map[string]string)
		for k, v := range s.Metric {
			if k != "__name__" {
				labels[k] = v
			}
		}
		out[group] = append(out[group], hardwareReading{Metric: metric, Labels: labels, Value: number(s.Value)})
	}
	return out, nil
}
