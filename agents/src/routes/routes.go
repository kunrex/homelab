// Package routes owns HTTP routing for future frontend and agent APIs.
package routes

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

// New constructs the router and registers its endpoints.
func New() http.Handler {
	mux := chi.NewRouter()
	RegisterHealth(mux)

	return mux
}

// RegisterHealth registers the liveness endpoint; it does not query Postgres.
func RegisterHealth(mux chi.Router) {
	mux.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
}
