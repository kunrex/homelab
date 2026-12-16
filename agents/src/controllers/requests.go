package controllers

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/interactions"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/runtime"
)

// RequestController handles host-owned withdrawal independently of socket leases.
type RequestController struct {
	store  *persistance.DeviceStore
	broker *interactions.Broker
}

func NewRequestController(store *persistance.DeviceStore, broker *interactions.Broker) *RequestController {
	return &RequestController{store: store, broker: broker}
}

// Cancel authenticates the host before validating the UUID; the body is ignored.
func (c *RequestController) Cancel(w http.ResponseWriter, r *http.Request) {
	if len(r.Header.Values("Authorization")) != 1 {
		writeJSON(w, http.StatusUnauthorized, models.ErrorResponse{Error: "invalid host credential"})

		return
	}
	identity, err := auth.AuthenticateHost(r.Context(), c.store, r.Header.Get("Authorization"))
	if err != nil {
		if errors.Is(err, auth.ErrUnauthorized) {
			writeJSON(w, http.StatusUnauthorized, models.ErrorResponse{Error: "invalid host credential"})
		} else {
			writeJSON(w, http.StatusServiceUnavailable, models.ErrorResponse{Error: "host authentication unavailable"})
		}

		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "request_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "invalid request ID"})

		return
	}
	err = c.broker.Cancel(identity, id.String())
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, runtime.ErrInteractionNotFound):
		writeJSON(w, http.StatusNotFound, models.ErrorResponse{Error: "request not found"})
	case errors.Is(err, runtime.ErrInteractionConflict):
		writeJSON(w, http.StatusConflict, models.ErrorResponse{Error: "request no longer pending"})
	default:
		writeJSON(w, http.StatusServiceUnavailable, models.ErrorResponse{Error: "request cancellation unavailable"})
	}
}
