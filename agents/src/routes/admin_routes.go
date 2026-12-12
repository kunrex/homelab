package routes

import (
	"github.com/go-chi/chi/v5"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/controllers"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/routing"
)

// RegisterAdmin wires priority administration behind the separate configured Bearer token.
func RegisterAdmin(mux chi.Router, store *persistance.DeviceStore, selector *routing.ClientSelector, adminToken string) {
	controller := controllers.NewAdminController(store, selector)
	protected := mux.With(auth.Admin(adminToken))
	protected.Get("/admin/clients", controller.ListClients)
	protected.Post("/admin/clients/{device_id}/push_up", controller.PushUp)
	protected.Post("/admin/clients/{device_id}/push_down", controller.PushDown)
}
