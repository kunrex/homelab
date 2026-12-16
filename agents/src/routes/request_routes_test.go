package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/kunrex/homelab/agents/src/runtime"
)

func TestRegisterRequestAuthenticatesBeforeInput(t *testing.T) {
	mux := chi.NewRouter()
	RegisterRequest(mux, nil, runtime.NewClientRegistry(), nil)
	for _, route := range []struct{ method, path string }{{http.MethodPost, "/requests/invalid/responses"}, {http.MethodDelete, "/requests/invalid"}} {
		for _, headers := range [][]string{nil, {"Bearer invalid"}, {"Basic invalid"}, {"Bearer invalid", "Bearer invalid"}} {
			request := httptest.NewRequest(route.method, route.path, strings.NewReader("invalid JSON"))
			for _, header := range headers {
				request.Header.Add("Authorization", header)
			}
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != http.StatusUnauthorized || response.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("response: %d %s", response.Code, response.Body.String())
			}
		}
	}
}
