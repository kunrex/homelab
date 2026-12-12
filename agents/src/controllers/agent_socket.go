package controllers

import (
	"errors"
	"net/http"
	"strings"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/runtime"
)

// AgentSocket authenticates the owning host before validating or upgrading.
func (c *SessionController) AgentSocket(w http.ResponseWriter, r *http.Request) {
	identity, ok := c.authenticate(w, r)
	if !ok {
		return
	}
	c.serveAgentSocket(w, r, identity)
}

// serveAgentSocket reserves before upgrade, then transfers connection and lease
// ownership to the manager. No connection work depends on the request context.
func (c *SessionController) serveAgentSocket(w http.ResponseWriter, r *http.Request, identity auth.Identity) {
	id, err := uuid.Parse(chi.URLParam(r, "session_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "invalid session ID"})

		return
	}
	lease, err := identity.AttachSession(c.sessions, id.String())
	if err != nil {
		status, message := http.StatusNotFound, "session not found"
		if errors.Is(err, runtime.ErrSessionAttached) {
			status, message = http.StatusConflict, "session already attached"
		}
		writeJSON(w, status, models.ErrorResponse{Error: message})

		return
	}

	// Reject incomplete handshakes as 400 rather than a protocol-version 426.
	if !socketHeaderToken(r.Header, "Connection", "upgrade") || !socketHeaderToken(r.Header, "Upgrade", "websocket") || r.Header.Get("Sec-WebSocket-Version") != "13" {
		lease.Release()
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "invalid websocket upgrade"})

		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		lease.Release()

		return
	}
	// Adopt also closes the connection and releases the lease on failure.
	_ = c.agents.Adopt(conn, id.String(), identity, lease)
}

func socketHeaderToken(header http.Header, name, token string) bool {
	for _, value := range header.Values(name) {
		for _, part := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}

	return false
}
