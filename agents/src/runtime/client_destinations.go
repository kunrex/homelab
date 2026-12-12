package runtime

import (
	"sync"

	"github.com/kunrex/homelab/agents/src/models"
)

// DestinationCandidate is already ordered by persistent preference.
type DestinationCandidate struct {
	ClientID     string
	Capabilities models.Capabilities
	Available    bool
	Connected    bool
}

// DestinationSnapshot contains public runtime IDs, independently selected per role.
type DestinationSnapshot struct {
	NotificationClientID string
	ActionClientID       string
}

// SelectClientDestinations has no session, active-view, or expiry policy.
func SelectClientDestinations(candidates []DestinationCandidate) DestinationSnapshot {
	var result DestinationSnapshot
	for _, candidate := range candidates {
		if !candidate.Available || !candidate.Connected {
			continue
		}
		if result.NotificationClientID == "" && candidate.Capabilities.Has(models.CanNotify) {
			result.NotificationClientID = candidate.ClientID
		}
		if result.ActionClientID == "" && candidate.Capabilities.Has(models.CanGiveAction) {
			result.ActionClientID = candidate.ClientID
		}
	}

	return result
}

// ClientDestinations publishes the pair atomically; its zero value is empty.
type ClientDestinations struct {
	mu      sync.RWMutex
	current DestinationSnapshot
}

func (d *ClientDestinations) Current() DestinationSnapshot {
	d.mu.RLock()
	defer d.mu.RUnlock()

	return d.current
}

func (d *ClientDestinations) Replace(snapshot DestinationSnapshot) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.current = snapshot
}

func (d *ClientDestinations) Select(candidates []DestinationCandidate) {
	d.Replace(SelectClientDestinations(candidates))
}
