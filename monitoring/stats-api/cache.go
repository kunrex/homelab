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
	cache      [2]cached
	refreshing bool
	tokens     float64
	lastToken  time.Time
}

type cached struct {
	until time.Time
	body  []byte
}

// two requests/second and burst of 5
func (a *api) allow(now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tokens = math.Min(5, a.tokens+now.Sub(a.lastToken).Seconds()*2)

	a.lastToken = now
	if a.tokens < 1 {
		return false
	}

	a.tokens--
	return true
}
