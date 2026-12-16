package controllers

import (
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/routing"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

// ClientController handles trusted enrollment, runtime availability, and capability replacement.
type ClientController struct {
	store    *persistance.DeviceStore
	clients  *runtime.ClientRegistry
	events   *transports.ClientManager
	selector *routing.ClientSelector
	views    *routing.SessionViews
}

func NewClientController(store *persistance.DeviceStore, clients *runtime.ClientRegistry, events *transports.ClientManager, selector *routing.ClientSelector, views *routing.SessionViews) *ClientController {
	return &ClientController{store: store, clients: clients, events: events, selector: selector, views: views}
}

// ClientEvents authenticates each connection; identity is never taken from URLs.
// The handler stays active until transport streaming has completely stopped.
func (c *ClientController) ClientEvents(w http.ResponseWriter, r *http.Request) {
	identity, ok := c.authenticate(w, r)
	if !ok {
		return
	}
	c.serveClientEvents(w, r, identity)
}

func (c *ClientController) serveClientEvents(w http.ResponseWriter, r *http.Request, identity auth.Identity) {
	if _, ok := w.(http.Flusher); !ok {
		writeJSON(w, http.StatusInternalServerError, models.ErrorResponse{Error: "client streaming unavailable"})

		return
	}
	client := identity.EnsureClient(c.clients)
	subscription, err := c.events.Subscribe(client.ID)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, models.ErrorResponse{Error: "client streaming unavailable"})

		return
	}
	defer subscription.Close()
	// Subscribe's lifecycle refresh has published current observer eligibility.
	// Serve writes connected before draining this subscription's queued snapshot.
	c.views.Publish()
	// Once streaming begins, an I/O error must not append a JSON response.
	_ = subscription.Serve(r.Context(), w)
}

// RegisterClient issues a credential once, persisting only its hash and enrollment configuration.
func (c *ClientController) RegisterClient(w http.ResponseWriter, r *http.Request) {
	var request models.RegisterClientRequest
	if err := decodeJSON(w, r, &request); err != nil || strings.TrimSpace(request.Name) == "" || request.Capabilities == nil || !request.Capabilities.Valid() {
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "a nonempty name and valid capabilities are required"})

		return
	}
	credential := uuid.NewString()
	if err := c.store.Enroll(r.Context(), strings.TrimSpace(request.Name), models.DeviceClient, *request.Capabilities, auth.HashCredential(credential)); err != nil {
		writeJSON(w, http.StatusInternalServerError, models.ErrorResponse{Error: "client enrollment unavailable"})

		return
	}
	if !refreshDestinations(w, r, c.selector) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, models.RegisterClientResponse{Credential: credential})
}

// authenticate rejects duplicate headers and requires a persisted client role before parsing bodies.
func (c *ClientController) authenticate(w http.ResponseWriter, r *http.Request) (auth.Identity, bool) {
	if len(r.Header.Values("Authorization")) != 1 {
		writeJSON(w, http.StatusUnauthorized, models.ErrorResponse{Error: "invalid client credential"})

		return auth.Identity{}, false
	}
	identity, err := auth.AuthenticateClient(r.Context(), c.store, r.Header.Get("Authorization"))
	if err != nil {
		if errors.Is(err, auth.ErrUnauthorized) {
			writeJSON(w, http.StatusUnauthorized, models.ErrorResponse{Error: "invalid client credential"})
		} else {
			writeJSON(w, http.StatusServiceUnavailable, models.ErrorResponse{Error: "client authentication unavailable"})
		}

		return auth.Identity{}, false
	}

	return identity, true
}

// ReportAvailability keeps explicit availability in memory and never accepts caller-supplied identity.
func (c *ClientController) ReportAvailability(w http.ResponseWriter, r *http.Request) {
	identity, ok := c.authenticate(w, r)
	if !ok {
		return
	}
	var request models.ClientAvailabilityRequest
	if err := decodeJSON(w, r, &request); err != nil || request.Available == nil {
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "available must be a boolean"})

		return
	}
	client := identity.ReportAvailability(c.clients, *request.Available)
	if !refreshDestinations(w, r, c.selector) {
		return
	}
	writeJSON(w, http.StatusOK, models.ClientAvailabilityResponse{ID: client.ID, Name: client.Name, Capabilities: client.Capabilities, Available: client.Available})
}

// ReplaceCapabilities replaces the complete persisted bitmap without allocating a runtime ID.
func (c *ClientController) ReplaceCapabilities(w http.ResponseWriter, r *http.Request) {
	identity, ok := c.authenticate(w, r)
	if !ok {
		return
	}
	var request models.ClientCapabilitiesRequest
	if err := decodeJSON(w, r, &request); err != nil || request.Capabilities == nil || !request.Capabilities.Valid() {
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "valid capabilities are required"})

		return
	}
	if err := identity.ReplaceCapabilities(r.Context(), c.store, *request.Capabilities); err != nil {
		if errors.Is(err, auth.ErrUnauthorized) {
			writeJSON(w, http.StatusUnauthorized, models.ErrorResponse{Error: "invalid client credential"})
		} else {
			writeJSON(w, http.StatusServiceUnavailable, models.ErrorResponse{Error: "client capability update unavailable"})
		}

		return
	}
	if !refreshDestinations(w, r, c.selector) {
		return
	}
	c.views.Publish()
	writeJSON(w, http.StatusOK, models.ClientCapabilitiesResponse{Capabilities: *request.Capabilities})
}
