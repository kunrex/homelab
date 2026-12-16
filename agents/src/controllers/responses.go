package controllers

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/interactions"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/runtime"
)

// ResponseController authenticates and validates HTTP input before coordinating delivery.
type ResponseController struct {
	clients *ClientController
	broker  *interactions.Broker
}

func NewResponseController(store *persistance.DeviceStore, clients *runtime.ClientRegistry, broker *interactions.Broker) *ResponseController {
	return &ResponseController{clients: NewClientController(store, clients, nil, nil, nil), broker: broker}
}

func (c *ResponseController) Submit(w http.ResponseWriter, r *http.Request) {
	identity, ok := c.clients.authenticate(w, r)
	if !ok {
		return
	}
	if !identity.CanGiveAction() {
		writeJSON(w, http.StatusForbidden, models.ErrorResponse{Error: "client cannot give actions"})

		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "request_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "invalid request ID"})

		return
	}
	var input models.SubmitResponseRequest
	if decodeJSON(w, r, &input) != nil {
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "invalid action response"})

		return
	}
	var status models.ResponseStatusEvent
	err = c.broker.ValidateResponse(id.String(), input)
	if err == nil {
		client := identity.EnsureClient(c.clients.clients)
		status, err = c.broker.Submit(id.String(), client.ID, input)
	}
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, status)
	case errors.Is(err, runtime.ErrInteractionNotFound):
		writeJSON(w, http.StatusNotFound, models.ErrorResponse{Error: "request not found"})
	case errors.Is(err, runtime.ErrInteractionConflict):
		writeJSON(w, http.StatusConflict, models.ErrorResponse{Error: "request no longer pending"})
	case errors.Is(err, runtime.ErrInvalidInteraction):
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "invalid action response"})
	default:
		writeJSON(w, http.StatusServiceUnavailable, models.FailedResponseError{Error: "agent delivery unavailable", ResponseStatusEvent: status})
	}
}
