package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type sample struct {
	Metric map[string]string   `json:"metric"`
	Value  []json.RawMessage   `json:"value"`
	Values [][]json.RawMessage `json:"values"`
}

type prometheus struct {
	base   string
	client *http.Client
}

type responseBody struct {
	Status string `json:"status"`
	Data   struct {
		Result []sample `json:"result"`
	} `json:"data"`
}

func (p prometheus) query(ctx context.Context, path string, params url.Values) ([]sample, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.base+path+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	res, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Prometheus HTTP %d", res.StatusCode)
	}

	body := responseBody{}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&body); err != nil {
		return nil, err
	}
	if body.Status != "success" {
		return nil, errors.New("Prometheus query failed")
	}

	return body.Data.Result, nil
}

func (p prometheus) query_single(ctx context.Context, expression string, end time.Time) ([]sample, error) {
	params := url.Values{"query": {expression}}
	params.Set("time", strconv.FormatInt(end.Unix(), 10))

	return p.query(ctx, "/api/v1/query", params)
}

func (p prometheus) query_range(ctx context.Context, expression string, start, end time.Time, step time.Duration) ([]sample, error) {
	if step <= 0 {
		return nil, fmt.Errorf("step less than 0 while sampling range")
	}

	params := url.Values{"query": {expression}}
	params.Set("start", strconv.FormatFloat(float64(start.UnixNano())/1e9, 'f', 9, 64))
	params.Set("end", strconv.FormatFloat(float64(end.UnixNano())/1e9, 'f', 9, 64))
	params.Set("step", strconv.FormatFloat(step.Seconds(), 'f', 9, 64))

	return p.query(ctx, "/api/v1/query_range", params)
}

func number(pair []json.RawMessage) *float64 {
	if len(pair) != 2 {
		return nil
	}

	var s string
	if json.Unmarshal(pair[1], &s) != nil {
		return nil
	}

	n, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return &n
}
