// Package routes owns HTTP routing for future frontend and agent APIs.
package routes

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/kunrex/homelab/agents/src/controllers"
	"github.com/kunrex/homelab/agents/src/interactions"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/routing"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

// New constructs the router and registers its endpoints.
func New(store *persistance.DeviceStore, hosts *runtime.HostRegistry, clients *runtime.ClientRegistry, sessions *runtime.SessionRegistry, agents *transports.AgentManager, frontends *transports.ClientManager, selector *routing.ClientSelector, adminToken string, broker *interactions.Broker, views *routing.SessionViews) http.Handler {
	mux := chi.NewRouter()
	RegisterHealth(mux)
	RegisterHost(mux, store, hosts)
	RegisterClient(mux, store, clients, frontends, selector, views)
	RegisterSession(mux, store, hosts, sessions, agents, views)
	RegisterAdmin(mux, store, selector, adminToken)
	RegisterRequest(mux, store, clients, broker)

	return mux
}

// RegisterHealth registers the liveness endpoint; it does not query Postgres.
func RegisterHealth(mux chi.Router) {
	mux.Get("/healthz", controllers.Health)
}
