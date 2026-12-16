package controllers

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/routing"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

// SessionController handles host-owned runtime session registration, state updates, and removal.
type SessionController struct {
	store    *persistance.DeviceStore
	hosts    *runtime.HostRegistry
	sessions *runtime.SessionRegistry
	agents   *transports.AgentManager
	views    *routing.SessionViews
}

func NewSessionController(store *persistance.DeviceStore, hosts *runtime.HostRegistry, sessions *runtime.SessionRegistry, manager *transports.AgentManager, views *routing.SessionViews) *SessionController {
	return &SessionController{store: store, hosts: hosts, sessions: sessions, agents: manager, views: views}
}

// authenticate checks the persisted host role before parsing session IDs or payloads.
func (c *SessionController) authenticate(w http.ResponseWriter, r *http.Request) (auth.Identity, bool) {
	if len(r.Header.Values("Authorization")) != 1 {
		writeJSON(w, http.StatusUnauthorized, models.ErrorResponse{Error: "invalid host credential"})

		return auth.Identity{}, false
	}
	identity, err := auth.AuthenticateHost(r.Context(), c.store, r.Header.Get("Authorization"))
	if err != nil {
		if errors.Is(err, auth.ErrUnauthorized) {
			writeJSON(w, http.StatusUnauthorized, models.ErrorResponse{Error: "invalid host credential"})
		} else {
			writeJSON(w, http.StatusServiceUnavailable, models.ErrorResponse{Error: "host authentication unavailable"})
		}

		return auth.Identity{}, false
	}

	return identity, true
}

// RegisterSession creates a distinct session without changing the host's activity.
func (c *SessionController) RegisterSession(w http.ResponseWriter, r *http.Request) {
	identity, ok := c.authenticate(w, r)
	if !ok {
		return
	}
	c.registerSession(w, r, identity)
}

// registerSession validates the authenticated request and builds an explicit public response.
func (c *SessionController) registerSession(w http.ResponseWriter, r *http.Request, identity auth.Identity) {
	var request models.RegisterSessionRequest
	if err := decodeJSON(w, r, &request); err != nil || strings.TrimSpace(request.Agent) == "" {
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "a nonempty agent is required"})

		return
	}
	session := identity.RegisterSession(c.hosts, c.sessions, strings.TrimSpace(request.Agent))
	c.views.Publish()
	writeJSON(w, http.StatusCreated, sessionResponse(session))
}

func sessionResponse(session models.Session) models.SessionResponse {
	return models.SessionResponse{ID: session.ID, HostID: session.HostID, Agent: session.Agent, State: session.State, Summary: session.Summary, UpdatedAt: session.UpdatedAt}
}

// UpdateSessionState authenticates before parsing the ID and strict state update payload.
func (c *SessionController) UpdateSessionState(w http.ResponseWriter, r *http.Request) {
	identity, ok := c.authenticate(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "session_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "invalid session ID"})

		return
	}
	var request models.UpdateSessionStateRequest
	if err := decodeJSON(w, r, &request); err != nil || request.State == "" {
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "invalid session state update"})

		return
	}
	session, err := identity.UpdateSessionState(c.sessions, id.String(), request.State)
	if errors.Is(err, runtime.ErrInvalidSessionState) {
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "invalid session state update"})

		return
	}
	if errors.Is(err, runtime.ErrSessionNotFound) {
		writeJSON(w, http.StatusNotFound, models.ErrorResponse{Error: "session not found"})

		return
	}
	if c.agents != nil {
		c.agents.NotifyInteractionChanges()
	}
	c.views.Publish()
	writeJSON(w, http.StatusOK, sessionResponse(session))
}

// UnregisterSession ignores the body and does not reveal whether another host owns the ID.
func (c *SessionController) UnregisterSession(w http.ResponseWriter, r *http.Request) {
	identity, ok := c.authenticate(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "session_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "invalid session ID"})

		return
	}
	if !identity.UnregisterSession(c.sessions, id.String()) {
		writeJSON(w, http.StatusNotFound, models.ErrorResponse{Error: "session not found"})

		return
	}
	if c.agents != nil {
		c.agents.NotifyInteractionChanges()
	}
	c.views.Publish()
	w.WriteHeader(http.StatusNoContent)
}
