package runtime

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/models"
)

var (
	ErrSessionAttached     = errors.New("session already attached")
	ErrSessionNotFound     = errors.New("session not found")
	ErrInvalidSessionState = errors.New("invalid session state update")
)

type ownedSession struct {
	owner   uuid.UUID
	session models.Session
}

// SessionRegistry holds runtime-only sessions and private enrollment ownership, without expiry.
type SessionRegistry struct {
	mu           sync.Mutex
	revision     uint64
	sessions     map[string]ownedSession
	attachments  map[string]*SessionLease
	requests     map[string]*interaction
	responses    map[string]*responseRecord
	correlations map[correlationKey]bool
}

func NewSessionRegistry() *SessionRegistry {
	return &SessionRegistry{sessions: make(map[string]ownedSession), attachments: make(map[string]*SessionLease), requests: make(map[string]*interaction), responses: make(map[string]*responseRecord), correlations: make(map[correlationKey]bool)}
}

// SessionLease reserves one connection without coupling runtime to networking.
// Release is idempotent; Context is cancelled on release or session removal.
type SessionLease struct {
	Context context.Context
	release func()
	cancel  context.CancelFunc
}

func (l *SessionLease) Release() {
	l.release()
}

// Attach atomically checks ownership and reserves the session's only connection.
func (r *SessionRegistry) Attach(owner uuid.UUID, id string) (*SessionLease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, exists := r.sessions[id]
	if !exists || entry.owner != owner {
		return nil, ErrSessionNotFound
	}
	if r.attachments[id] != nil {
		return nil, ErrSessionAttached
	}
	ctx, cancel := context.WithCancel(context.Background())
	lease := &SessionLease{Context: ctx, cancel: cancel}
	lease.release = func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.attachments[id] == lease {
			delete(r.attachments, id)
		}
		r.endInteractions(id, lease, false)
		cancel()
	}
	r.attachments[id] = lease

	return lease, nil
}

// Register creates a distinct idle session even for the same host and agent.
func (r *SessionRegistry) Register(owner uuid.UUID, hostID, agent string) models.Session {
	r.mu.Lock()
	defer r.mu.Unlock()

	session := models.Session{ID: uuid.NewString(), HostID: hostID, Agent: agent, State: models.StateIdle, Summary: "", UpdatedAt: time.Now().UTC()}
	r.sessions[session.ID] = ownedSession{owner: owner, session: session}
	r.revision++

	return session
}

// Snapshot returns independent public sessions and their revision under the same lock.
func (r *SessionRegistry) Snapshot() (uint64, []models.Session) {
	r.mu.Lock()
	defer r.mu.Unlock()

	sessions := make([]models.Session, 0, len(r.sessions))
	for _, entry := range r.sessions {
		sessions = append(sessions, entry.session)
	}

	return r.revision, sessions
}

// UpdateState changes only state and server UTC update time for the exact enrollment owner.
func (r *SessionRegistry) UpdateState(owner uuid.UUID, id, update string) (models.Session, error) {
	return r.updateState(owner, id, nil, update)
}

// UpdateAttachedState requires the exact active lease as well as enrollment ownership.
func (r *SessionRegistry) UpdateAttachedState(owner uuid.UUID, id string, lease *SessionLease, update string) (models.Session, error) {
	if lease == nil {
		return models.Session{}, ErrSessionNotFound
	}

	return r.updateState(owner, id, lease, update)
}

func (r *SessionRegistry) updateState(owner uuid.UUID, id string, lease *SessionLease, update string) (models.Session, error) {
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
	// Release and Unregister cancel under this same lock, so a retired reader
	// cannot mutate state after its reservation has been released or replaced.
	if !exists || entry.owner != owner || (lease != nil && (r.attachments[id] != lease || lease.Context.Err() != nil)) {
		r.mu.Unlock()

		return models.Session{}, ErrSessionNotFound
	}
	entry.session.State = state
	entry.session.UpdatedAt = time.Now().UTC()
	r.sessions[id] = entry
	r.revision++
	if update == "completed" {
		r.endInteractions(id, nil, true)
	}
	r.mu.Unlock()

	if state == models.StateNeedsInput {
		handleNeedsInput(entry.session)
	}

	return entry.session, nil
}

func handleNeedsInput(session models.Session) {
	// Compatibility: standalone needs_input is state-only. WS request creates interactions.
}

// Unregister removes a session only for its exact enrollment owner; absent and foreign IDs are equivalent.
func (r *SessionRegistry) Unregister(owner uuid.UUID, id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, exists := r.sessions[id]
	if !exists || entry.owner != owner {
		return false
	}
	r.endInteractions(id, nil, true)
	delete(r.sessions, id)
	r.revision++
	if lease := r.attachments[id]; lease != nil {
		// Release also locks the registry, so cancel directly while holding this lock.
		delete(r.attachments, id)
		lease.cancel()
	}

	return true
}
