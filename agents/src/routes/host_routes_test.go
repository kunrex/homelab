package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/kunrex/homelab/agents/src/runtime"
)

func TestRegisterHost(t *testing.T) {
	mux := chi.NewRouter()
	RegisterHost(mux, nil, runtime.NewHostRegistry())
	for _, tt := range []struct {
		method string
		path   string
		status int
	}{
		{http.MethodPost, "/hosts/register", http.StatusBadRequest},
		{http.MethodPost, "/hosts/activity", http.StatusUnauthorized},
		{http.MethodGet, "/hosts/register", http.StatusMethodNotAllowed},
		{http.MethodGet, "/hosts/activity", http.StatusMethodNotAllowed},
		{http.MethodPut, "/hosts/activity", http.StatusMethodNotAllowed},
		{http.MethodGet, "/hosts", http.StatusNotFound},
	} {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(tt.method, tt.path, nil))
			if w.Code != tt.status {
				t.Fatalf("status = %d, want %d", w.Code, tt.status)
			}
		})
	}
}
