package runtime

import (
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/models"
)

type ownedSession struct {
	owner   uuid.UUID
	session models.Session
}

// SessionRegistry holds runtime-only sessions and private enrollment ownership, without expiry.
type SessionRegistry struct {
	mu       sync.Mutex
	sessions map[string]ownedSession
}

func NewSessionRegistry() *SessionRegistry {
	return &SessionRegistry{sessions: make(map[string]ownedSession)}
}

// Register creates a distinct idle session even for the same host and agent.
func (r *SessionRegistry) Register(owner uuid.UUID, hostID, agent string) models.Session {
	r.mu.Lock()
	defer r.mu.Unlock()

	session := models.Session{ID: uuid.NewString(), HostID: hostID, Agent: agent, State: models.StateIdle, Summary: "", UpdatedAt: time.Now().UTC()}
	r.sessions[session.ID] = ownedSession{owner: owner, session: session}

	return session
}

// Unregister removes a session only for its exact enrollment owner; absent and foreign IDs are equivalent.
func (r *SessionRegistry) Unregister(owner uuid.UUID, id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, exists := r.sessions[id]
	if !exists || entry.owner != owner {
		return false
	}
	delete(r.sessions, id)

	return true
}
