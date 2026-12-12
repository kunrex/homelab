package controllers

import (
	"net/http"

	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/routing"
)

// Mutations have already succeeded when refresh runs. A refresh failure clears
// selection and returns 503, not a rollback of the accepted mutation.
func refreshDestinations(w http.ResponseWriter, r *http.Request, selector *routing.ClientSelector) bool {
	if err := selector.Refresh(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, models.ErrorResponse{Error: "client destinations unavailable"})

		return false
	}

	return true
}
