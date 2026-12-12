package runtime

import (
	"sync"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/models"
)

type clientEntry struct {
	id        string
	available bool
}

// ClientRegistry owns runtime IDs and explicit availability, without expiry or active views.
// Capabilities come from authentication, not a runtime cache.
type ClientRegistry struct {
	mu      sync.Mutex
	clients map[uuid.UUID]clientEntry
}

// ClientSnapshot contains no cached capabilities or persistent identity in its value.
type ClientSnapshot struct {
	ClientID  string
	Available bool
}

// Snapshot returns an independent copy keyed by internal enrollment identity.
func (r *ClientRegistry) Snapshot() map[uuid.UUID]ClientSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := make(map[uuid.UUID]ClientSnapshot, len(r.clients))
	for id, entry := range r.clients {
		result[id] = ClientSnapshot{ClientID: entry.id, Available: entry.available}
	}

	return result
}

func NewClientRegistry() *ClientRegistry {
	return &ClientRegistry{clients: make(map[uuid.UUID]clientEntry)}
}

// EnsureClient allocates an initially unavailable runtime ID, preserving existing
// availability. Capabilities are supplied by authentication, never cached.
func (r *ClientRegistry) EnsureClient(enrollmentID uuid.UUID, name string, capabilities models.Capabilities) models.ClientAvailability {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, exists := r.clients[enrollmentID]
	if !exists {
		entry.id = uuid.NewString()
		r.clients[enrollmentID] = entry
	}

	return models.ClientAvailability{Client: models.Client{ID: entry.id, Name: name, Capabilities: capabilities}, Available: entry.available}
}

// ReportAvailability allocates an ID on the first report, including an unavailable report.
func (r *ClientRegistry) ReportAvailability(enrollmentID uuid.UUID, name string, capabilities models.Capabilities, available bool) models.ClientAvailability {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, exists := r.clients[enrollmentID]
	if !exists {
		entry.id = uuid.NewString()
	}
	entry.available = available
	r.clients[enrollmentID] = entry

	return models.ClientAvailability{Client: models.Client{ID: entry.id, Name: name, Capabilities: capabilities}, Available: available}
}
