package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/kunrex/homelab/agents/src/runtime"
)

func TestRegisterHealth(t *testing.T) {
	mux := chi.NewRouter()
	RegisterHealth(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if w.Code != http.StatusOK || w.Body.String() != "ok\n" {
		t.Fatalf("response = %d %q, want 200 %q", w.Code, w.Body.String(), "ok\n")
	}
	if got := w.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Fatalf("content type = %q, want text/plain; charset=utf-8", got)
	}
}

func TestRoutes(t *testing.T) {
	// No database is initialized: healthz is strictly a liveness check.
	handler := New(nil, runtime.NewHostRegistry(), runtime.NewClientRegistry(), runtime.NewSessionRegistry(), nil, nil, nil, "", nil, nil)
	for _, tt := range []struct {
		method string
		path   string
		status int
		body   string
	}{
		{http.MethodGet, "/healthz", http.StatusOK, "ok\n"},
		{http.MethodPost, "/healthz", http.StatusMethodNotAllowed, ""},
		{http.MethodGet, "/unknown", http.StatusNotFound, ""},
		{http.MethodPost, "/sessions/register", http.StatusUnauthorized, "{\"error\":\"invalid host credential\"}\n"},
		{http.MethodDelete, "/sessions/invalid", http.StatusUnauthorized, "{\"error\":\"invalid host credential\"}\n"},
		{http.MethodGet, "/sessions/invalid/ws", http.StatusUnauthorized, "{\"error\":\"invalid host credential\"}\n"},
	} {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(tt.method, tt.path, nil))
			if w.Code != tt.status {
				t.Fatalf("status = %d, want %d", w.Code, tt.status)
			}
			if tt.body != "" && w.Body.String() != tt.body {
				t.Fatalf("body = %q, want %q", w.Body.String(), tt.body)
			}
			if tt.status == http.StatusOK && w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
				t.Fatalf("content type = %q, want text/plain; charset=utf-8", w.Header().Get("Content-Type"))
			}
		})
	}
}
