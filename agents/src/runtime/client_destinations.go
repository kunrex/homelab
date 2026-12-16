package runtime

import (
	"slices"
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
	ObserverClientIDs    []string
}

// SelectClientDestinations has no session, active-view, or expiry policy.
func SelectClientDestinations(candidates []DestinationCandidate) DestinationSnapshot {
	var result DestinationSnapshot
	for _, candidate := range candidates {
		if candidate.Connected && candidate.Capabilities.Has(models.CanShowHistory) {
			result.ObserverClientIDs = append(result.ObserverClientIDs, candidate.ClientID)
		}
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

// ClientDestinations publishes independent destinations and all inventory observers atomically.
type ClientDestinations struct {
	mu      sync.RWMutex
	current DestinationSnapshot
}

func (d *ClientDestinations) Current() DestinationSnapshot {
	d.mu.RLock()
	defer d.mu.RUnlock()

	snapshot := d.current
	snapshot.ObserverClientIDs = slices.Clone(snapshot.ObserverClientIDs)

	return snapshot
}

func (d *ClientDestinations) Replace(snapshot DestinationSnapshot) {
	d.mu.Lock()
	defer d.mu.Unlock()
	snapshot.ObserverClientIDs = slices.Clone(snapshot.ObserverClientIDs)
	d.current = snapshot
}

func (d *ClientDestinations) Select(candidates []DestinationCandidate) {
	d.Replace(SelectClientDestinations(candidates))
}
