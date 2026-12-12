package runtime

import (
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/models"
)

var (
	ErrSessionNotFound     = errors.New("session not found")
	ErrInvalidSessionState = errors.New("invalid session state update")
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

// UpdateState changes only state and server UTC update time for the exact enrollment owner.
func (r *SessionRegistry) UpdateState(owner uuid.UUID, id, update string) (models.Session, error) {
	var state models.AgentState
	switch update {
	case "working":
		state = models.StateWorking
	case "completed":
		state = models.StateIdle
	case "needs_input":
		state = models.StateNeedsInput
	default:
		return models.Session{}, ErrInvalidSessionState
	}

	r.mu.Lock()
	entry, exists := r.sessions[id]
	if !exists || entry.owner != owner {
		r.mu.Unlock()

		return models.Session{}, ErrSessionNotFound
	}
	entry.session.State = state
	entry.session.UpdatedAt = time.Now().UTC()
	r.sessions[id] = entry
	r.mu.Unlock()

	if state == models.StateNeedsInput {
		handleNeedsInput(entry.session)
	}

	return entry.session, nil
}

func handleNeedsInput(session models.Session) {
	// TODO: Outstanding requests and notification delivery are not implemented; state is updated now.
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
