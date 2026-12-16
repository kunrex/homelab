package routes

import (
	"github.com/go-chi/chi/v5"
	"github.com/kunrex/homelab/agents/src/controllers"
	"github.com/kunrex/homelab/agents/src/interactions"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/runtime"
)

// RegisterRequest registers frontend answers and host-owned request withdrawal.
func RegisterRequest(mux chi.Router, store *persistance.DeviceStore, clients *runtime.ClientRegistry, broker *interactions.Broker) {
	controller := controllers.NewResponseController(store, clients, broker)
	mux.Post("/requests/{request_id}/responses", controller.Submit)
	requests := controllers.NewRequestController(store, broker)
	mux.Delete("/requests/{request_id}", requests.Cancel)
}
