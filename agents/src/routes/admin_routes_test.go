package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/kunrex/homelab/agents/src/runtime"
)

func TestRegisterAdmin(t *testing.T) {
	mux := chi.NewRouter()
	RegisterAdmin(mux, nil, nil, "admin-secret")
	for _, test := range []struct {
		method, path, token string
		status              int
	}{
		{"GET", "/admin/clients", "", 401},
		{"POST", "/admin/clients/invalid/push_up", "", 401},
		{"POST", "/admin/clients/invalid/push_down", "", 401},
		{"POST", "/admin/clients/invalid/push_up", "admin-secret", 400},
		{"POST", "/admin/clients/invalid/push_down", "admin-secret", 400},
		{"POST", "/admin/clients", "admin-secret", 405},
		{"GET", "/admin/clients/invalid/push_up", "admin-secret", 405},
		{"GET", "/admin/clients/invalid/push_down", "admin-secret", 405},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(test.method, test.path, nil)
		if test.token != "" {
			r.Header.Set("Authorization", "Bearer "+test.token)
		}
		mux.ServeHTTP(w, r)
		if w.Code != test.status {
			t.Fatalf("%s %s: status = %d, want %d", test.method, test.path, w.Code, test.status)
		}
	}
	// New must wire the admin routes even when access is disabled (no DB touched).
	handler := New(nil, runtime.NewHostRegistry(), runtime.NewClientRegistry(), runtime.NewSessionRegistry(), nil, nil, nil, "", nil, nil)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/admin/clients", nil)
	r.Header.Set("Authorization", "Bearer admin-secret")
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("disabled admin status = %d", w.Code)
	}
}
