package routes

import (
	"github.com/go-chi/chi/v5"
	"github.com/kunrex/homelab/agents/src/controllers"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/routing"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

// RegisterSession registers host-authenticated runtime session creation, state updates, and removal.
func RegisterSession(mux chi.Router, store *persistance.DeviceStore, hosts *runtime.HostRegistry, sessions *runtime.SessionRegistry, manager *transports.AgentManager, views *routing.SessionViews) {
	controller := controllers.NewSessionController(store, hosts, sessions, manager, views)
	mux.Post("/sessions/register", controller.RegisterSession)
	mux.Delete("/sessions/{session_id}", controller.UnregisterSession)
	mux.Patch("/sessions/{session_id}/state", controller.UpdateSessionState)
	mux.Get("/sessions/{session_id}/ws", controller.AgentSocket)
}
