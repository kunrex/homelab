package controllers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/runtime"
)

// HostController handles trusted enrollment and authenticated runtime activity.
type HostController struct {
	store *persistance.DeviceStore
	hosts *runtime.HostRegistry
}

func NewHostController(store *persistance.DeviceStore, hosts *runtime.HostRegistry) *HostController {
	return &HostController{store: store, hosts: hosts}
}

// RegisterHost issues a credential once, persisting only its hash.
func (c *HostController) RegisterHost(w http.ResponseWriter, r *http.Request) {
	var request models.RegisterHostRequest
	if err := decodeJSON(w, r, &request); err != nil || strings.TrimSpace(request.Name) == "" {
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "a nonempty name is required"})

		return
	}
	credential := uuid.NewString()
	if err := c.store.Enroll(r.Context(), strings.TrimSpace(request.Name), models.DeviceHost, 0, auth.HashCredential(credential)); err != nil {
		writeJSON(w, http.StatusInternalServerError, models.ErrorResponse{Error: "host enrollment unavailable"})

		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, models.RegisterHostResponse{Credential: credential})
}

// ReportActivity authenticates before parsing the payload; caller-supplied identity is not accepted.
func (c *HostController) ReportActivity(w http.ResponseWriter, r *http.Request) {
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
	var request models.HostActivityRequest
	if err := decodeJSON(w, r, &request); err != nil || request.Active == nil {
		writeJSON(w, http.StatusBadRequest, models.ErrorResponse{Error: "active must be a boolean"})

		return
	}
	host := identity.ReportActivity(c.hosts, *request.Active)
	writeJSON(w, http.StatusOK, models.HostActivityResponse{ID: host.ID, Name: host.Name, Active: host.Active})
}

// decodeJSON accepts one object with defined fields and a maximum body size of 4 KiB.
func decodeJSON(w http.ResponseWriter, r *http.Request, value any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("expected one JSON value")
	}

	return nil
}

// writeJSON keeps API responses and errors in JSON without exposing storage details.
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
