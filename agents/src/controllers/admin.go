package controllers

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/routing"
)

// AdminController exposes persisted client configuration, never runtime presence or credentials.
type AdminController struct {
	store    *persistance.DeviceStore
	selector *routing.ClientSelector
}

func NewAdminController(store *persistance.DeviceStore, selector *routing.ClientSelector) *AdminController {
	return &AdminController{store: store, selector: selector}
}

// ListClients returns an explicit admin response using stable enrollment IDs.
func (c *AdminController) ListClients(w http.ResponseWriter, r *http.Request) {
	clients, err := c.store.ListClientPriorities(r.Context())
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, models.ErrorResponse{Error: "client priorities unavailable"})

		return
	}
	response := models.AdminClientsResponse{Clients: make([]models.AdminClientResponse, 0, len(clients))}
	for _, client := range clients {
		response.Clients = append(response.Clients, models.AdminClientResponse{DeviceID: client.DeviceID.String(), Name: client.Name, Capabilities: client.Capabilities, Priority: client.Priority})
	}
	writeJSON(w, http.StatusOK, response)
}

// PushUp moves a client toward the highest preference slot.
func (c *AdminController) PushUp(w http.ResponseWriter, r *http.Request) {
	c.move(w, r, true)
}

// PushDown moves a client toward the lowest preference slot.
func (c *AdminController) PushDown(w http.ResponseWriter, r *http.Request) {
	c.move(w, r, false)
}

// move treats a boundary move as successful and does not accept identity or tokens in bodies.
func (c *AdminController) move(w http.ResponseWriter, r *http.Request, up bool) {
	id, err := uuid.Parse(chi.URLParam(r, "device_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "invalid device ID"})

		return
	}
	if err := c.store.MoveClientPriority(r.Context(), id, up); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, models.ErrorResponse{Error: "client not found"})
		} else {
			writeJSON(w, http.StatusServiceUnavailable, models.ErrorResponse{Error: "client priorities unavailable"})
		}

		return
	}
	if !refreshDestinations(w, r, c.selector) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
