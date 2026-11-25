package main

import (
	"math"
	"sync"
	"time"
)

type api struct {
	prom       prometheus
	metrics    map[string]string
	namespaces string
	mu         sync.Mutex
	cache      [6]cached
	refreshing [6]bool
	tokens     float64
	lastToken  time.Time
}

type cached struct {
	until time.Time
	body  []byte
}

const requestBurst = 6 // Two simultaneous loads of the three independent widgets.

// Two requests/second; shared across routes, including cache hits and invalid requests.
func (a *api) allow(now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.tokens = math.Min(requestBurst, a.tokens+now.Sub(a.lastToken).Seconds()*2)
	a.lastToken = now
	if a.tokens < 1 {
		return false
	}

	a.tokens--
	return true
}
