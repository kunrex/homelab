// Package routes owns HTTP routing for future frontend and agent APIs.
package routes

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/kunrex/homelab/agents/src/controllers"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/runtime"
)

// New constructs the router and registers its endpoints.
func New(store *persistance.DeviceStore, hosts *runtime.HostRegistry, clients *runtime.ClientRegistry, sessions *runtime.SessionRegistry, adminToken string) http.Handler {
	mux := chi.NewRouter()
	RegisterHealth(mux)
	RegisterHost(mux, store, hosts)
	RegisterClient(mux, store, clients)
	RegisterSession(mux, store, hosts, sessions)
	RegisterAdmin(mux, store, adminToken)

	return mux
}

// RegisterHealth registers the liveness endpoint; it does not query Postgres.
func RegisterHealth(mux chi.Router) {
	mux.Get("/healthz", controllers.Health)
}
