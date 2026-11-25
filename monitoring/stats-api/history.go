package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"
)

var (
	metrics = []string{"cpuPercent", "networkReceiveBytesPerSecond", "networkTransmitBytesPerSecond"}
)

func historyRange(s string) (time.Duration, error) {
	switch s {
	case "", "1h":
		return time.Hour, nil
	case "12h":
		return 12 * time.Hour, nil
	default:
		return 0, errors.New("range must be 1h or 12h")
	}
}

func (a *api) history(ctx context.Context, now time.Time, span time.Duration) (map[string]any, error) {
	step := span / 59
	start := now.Add(-span)
	timestamps := make([]int64, 60)
	for i := range timestamps {
		timestamps[i] = start.Add(time.Duration(i) * step).UnixMilli()
	}

	historyMetrics := make(map[string][]*float64)
	for _, name := range metrics {
		series, err := a.prom.query_range(ctx, a.metrics[name], start, now, step)
		if err != nil {
			return nil, err
		}

		values := make([]*float64, 60)
		if len(series) > 0 {
			for _, pair := range series[0].Values {
				if len(pair) != 2 {
					continue
				}
				var ts float64
				if json.Unmarshal(pair[0], &ts) != nil {
					continue
				}
				i := int(math.Round((ts - float64(start.UnixNano())/1e9) / step.Seconds()))
				if i >= 0 && i < 60 {
					values[i] = number(pair)
				}
			}
		}

		historyMetrics[name] = values
	}

	return map[string]any{
		"timestamps":  timestamps,
		"metrics":     historyMetrics,
		"stepSeconds": step.Seconds(),
	}, nil
}
