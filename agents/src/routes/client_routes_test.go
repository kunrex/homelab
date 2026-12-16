package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/kunrex/homelab/agents/src/runtime"
)

func TestRegisterClient(t *testing.T) {
	mux := chi.NewRouter()
	RegisterClient(mux, nil, runtime.NewClientRegistry(), nil, nil, nil)
	for _, test := range []struct {
		method string
		path   string
		status int
	}{
		{http.MethodPost, "/clients/register", http.StatusBadRequest},
		{http.MethodPost, "/clients/availability", http.StatusUnauthorized},
		{http.MethodGet, "/clients/events", http.StatusUnauthorized},
		{http.MethodPost, "/clients/events", http.StatusMethodNotAllowed},
		{http.MethodPatch, "/clients/capabilities", http.StatusUnauthorized},
		{http.MethodGet, "/clients/register", http.StatusMethodNotAllowed},
		{http.MethodGet, "/clients/availability", http.StatusMethodNotAllowed},
		{http.MethodPost, "/clients/capabilities", http.StatusMethodNotAllowed},
		{http.MethodGet, "/clients", http.StatusNotFound},
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(test.method, test.path, nil))
		if w.Code != test.status {
			t.Fatalf("%s %s: status = %d, want %d", test.method, test.path, w.Code, test.status)
		}
	}
}
