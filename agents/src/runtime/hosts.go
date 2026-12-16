package runtime

import (
	"sync"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/models"
)

// HostRegistry owns runtime IDs and explicit activity; entries never expire automatically.
type HostRegistry struct {
	mu    sync.Mutex
	hosts map[uuid.UUID]models.Host
}

func NewHostRegistry() *HostRegistry {
	return &HostRegistry{hosts: make(map[uuid.UUID]models.Host)}
}

// EnsureHost allocates an inactive host only when absent, preserving existing activity.
func (r *HostRegistry) EnsureHost(enrollmentID uuid.UUID, name string) models.Host {
	r.mu.Lock()
	defer r.mu.Unlock()

	host, exists := r.hosts[enrollmentID]
	if !exists {
		host.ID = uuid.NewString()
	}
	host.Name = name
	r.hosts[enrollmentID] = host

	return host
}

// NamesSnapshot copies names keyed only by public runtime host ID.
func (r *HostRegistry) NamesSnapshot() map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()

	names := make(map[string]string, len(r.hosts))
	for _, host := range r.hosts {
		names[host.ID] = host.Name
	}

	return names
}

// ReportActivity allocates an ID on the first report, including an inactive report.
func (r *HostRegistry) ReportActivity(enrollmentID uuid.UUID, name string, active bool) models.Host {
	r.mu.Lock()
	defer r.mu.Unlock()

	host, exists := r.hosts[enrollmentID]
	if !exists {
		host.ID = uuid.NewString()
	}
	host.Name = name
	host.Active = active
	r.hosts[enrollmentID] = host

	return host
}
