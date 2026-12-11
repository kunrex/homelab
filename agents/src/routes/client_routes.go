package routes

import (
	"github.com/go-chi/chi/v5"
	"github.com/kunrex/homelab/agents/src/controllers"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/runtime"
)

// RegisterClient registers trusted enrollment and authenticated client configuration/reporting.
func RegisterClient(mux chi.Router, store *persistance.DeviceStore, clients *runtime.ClientRegistry) {
	controller := controllers.NewClientController(store, clients)
	mux.Post("/clients/register", controller.RegisterClient)
	mux.Post("/clients/availability", controller.ReportAvailability)
	mux.Patch("/clients/capabilities", controller.ReplaceCapabilities)
}
