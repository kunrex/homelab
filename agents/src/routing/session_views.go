package routing

import (
	"sort"

	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

// SessionViews builds current inventory and broadcasts to all published observers, without DB work.
type SessionViews struct {
	sessions     *runtime.SessionRegistry
	hosts        *runtime.HostRegistry
	destinations *runtime.ClientDestinations
	frontends    *transports.ClientManager
}

func NewSessionViews(sessions *runtime.SessionRegistry, hosts *runtime.HostRegistry, destinations *runtime.ClientDestinations, frontends *transports.ClientManager) *SessionViews {
	return &SessionViews{sessions: sessions, hosts: hosts, destinations: destinations, frontends: frontends}
}

// Snapshot reads sessions before names: registration ensures the host before creating its session.
func (v *SessionViews) Snapshot() models.SessionsSnapshot {
	revision, sessions := v.sessions.Snapshot()
	names := v.hosts.NamesSnapshot()
	groups := make(map[string][]models.SessionResponse)
	for _, session := range sessions {
		groups[session.HostID] = append(groups[session.HostID], models.SessionResponse{ID: session.ID, HostID: session.HostID, Agent: session.Agent, State: session.State, Summary: session.Summary, UpdatedAt: session.UpdatedAt})
	}
	result := models.SessionsSnapshot{Revision: revision, Hosts: make([]models.SessionsHostResponse, 0, len(groups))}
	for id, sessions := range groups {
		sort.Slice(sessions, func(i, j int) bool { return sessions[i].ID < sessions[j].ID })
		result.Hosts = append(result.Hosts, models.SessionsHostResponse{ID: id, Name: names[id], Sessions: sessions})
	}
	sort.Slice(result.Hosts, func(i, j int) bool {
		if result.Hosts[i].Name == result.Hosts[j].Name {
			return result.Hosts[i].ID < result.Hosts[j].ID
		}

		return result.Hosts[i].Name < result.Hosts[j].Name
	})

	return result
}

// Publish holds no coordinator, registry, or transport lock over Send or lifecycle callbacks.
// Concurrent publications may arrive out of order; frontends retain the highest revision.
func (v *SessionViews) Publish() {
	if v == nil {
		return
	}
	snapshot := v.Snapshot()
	for _, id := range v.destinations.Current().ObserverClientIDs {
		_ = v.frontends.Send(id, "sessions_snapshot", snapshot)
	}
}
