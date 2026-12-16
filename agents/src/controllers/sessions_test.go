package controllers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/runtime"
)

func TestSessionRegistrationInvalidPayloads(t *testing.T) {
	controller := NewSessionController(nil, runtime.NewHostRegistry(), runtime.NewSessionRegistry(), nil, nil)
	for _, body := range []string{"", "{", "null", "[]", `{}`, `{"agent":null}`, `{"agent":"  "}`, `{"agent":true}`, `{"agent":123}`, `{"agent":"pi"} {}`, `{"agent":"pi","host_id":"forged"}`, `{"agent":"` + strings.Repeat("x", 4096) + `"}`, `{"agent":"pi"}` + strings.Repeat(" ", 4096)} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/sessions/register", strings.NewReader(body))
		r.ContentLength = -1
		controller.registerSession(w, r, auth.Identity{})
		if w.Code != http.StatusBadRequest || w.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("body %q: got %d %s", body, w.Code, w.Body.String())
		}
	}
}

func TestSessionRegistrationExplicitResponse(t *testing.T) {
	controller := NewSessionController(nil, runtime.NewHostRegistry(), runtime.NewSessionRegistry(), nil, nil)
	w := httptest.NewRecorder()
	controller.registerSession(w, httptest.NewRequest(http.MethodPost, "/sessions/register", strings.NewReader(`{"agent":" pi "}`)), auth.Identity{})
	var response models.SessionResponse
	var fields map[string]any
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &response) != nil || json.Unmarshal(w.Body.Bytes(), &fields) != nil || len(fields) != 6 || response.Agent != "pi" || response.State != models.StateIdle || response.Summary != "" || response.ID == "" || response.HostID == "" || response.UpdatedAt.IsZero() {
		t.Fatalf("unexpected response: %d %s", w.Code, w.Body.String())
	}
}

func TestSessionHandlersAuthenticateFirst(t *testing.T) {
	controller := NewSessionController(nil, runtime.NewHostRegistry(), runtime.NewSessionRegistry(), nil, nil)
	for _, handler := range []http.HandlerFunc{controller.RegisterSession, controller.UnregisterSession, controller.UpdateSessionState, controller.AgentSocket} {
		for _, headers := range [][]string{nil, {"Basic foo"}, {"Bearer invalid"}, {"Bearer d9428888-122b-4aab-8e96-123456789abc", "Bearer d9428888-122b-4aab-8e96-123456789abc"}} {
			r := httptest.NewRequest(http.MethodPost, "/sessions/invalid", strings.NewReader("not json"))
			for _, header := range headers {
				r.Header.Add("Authorization", header)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized || w.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("headers %q: got %d %s", headers, w.Code, w.Body.String())
			}
		}
	}
}
