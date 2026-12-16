package controllers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/runtime"
)

func TestClientRegistrationInvalidPayloads(t *testing.T) {
	controller := NewClientController(nil, runtime.NewClientRegistry(), nil, nil, nil)
	for _, body := range []string{"", "{", "null", "[]", `{}`, `{"name":null,"capabilities":0}`, `{"name":"  ","capabilities":0}`, `{"name":"ok"}`, `{"name":"ok","capabilities":null}`, `{"name":"ok","capabilities":-1}`, `{"name":"ok","capabilities":1.5}`, `{"name":"ok","capabilities":8}`, `{"name":"ok","capabilities":4294967296}`, `{"name":"ok","capabilities":"1"}`, `{"name":"ok","capabilities":true}`, `{"name":"ok","capabilities":0,"kind":"host"}`, `{"name":"ok","capabilities":0} {}`, `{"name":"` + strings.Repeat("x", 4096) + `","capabilities":0}`} {
		w := httptest.NewRecorder()
		controller.RegisterClient(w, httptest.NewRequest(http.MethodPost, "/clients/register", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest || w.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("body %q: got %d %s", body, w.Code, w.Body.String())
		}
	}
}

func TestClientAuthenticatesBeforePayload(t *testing.T) {
	controller := NewClientController(nil, runtime.NewClientRegistry(), nil, nil, nil)
	for _, handler := range []http.HandlerFunc{controller.ReportAvailability, controller.ReplaceCapabilities, controller.ClientEvents} {
		for _, headers := range [][]string{nil, {"Basic foo"}, {"Bearer invalid"}, {"Bearer d9428888-122b-4aab-8e96-123456789abc", "Bearer d9428888-122b-4aab-8e96-123456789abc"}} {
			r := httptest.NewRequest(http.MethodPost, "/clients/availability", strings.NewReader("not json"))
			for _, header := range headers {
				r.Header.Add("Authorization", header)
			}
			w := httptest.NewRecorder()
			handler(w, r)
			if w.Code != http.StatusUnauthorized || w.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("headers %q: got %d %s", headers, w.Code, w.Body.String())
			}
		}
	}
}

func TestDecodeClientPayloads(t *testing.T) {
	for _, body := range []string{"", "{", "null", "[]", `{}`, `{"available":null}`, `{"available":"false"}`, `{"available":0}`, `{"available":false} {}`, `{"available":true,"id":"forged"}`} {
		var request models.ClientAvailabilityRequest
		r := httptest.NewRequest(http.MethodPost, "/clients/availability", strings.NewReader(body))
		if err := decodeJSON(httptest.NewRecorder(), r, &request); err == nil && request.Available != nil {
			t.Fatalf("accepted invalid availability %q", body)
		}
	}
	for _, body := range []string{`{"available":true}`, `{"available":false}`} {
		var request models.ClientAvailabilityRequest
		r := httptest.NewRequest(http.MethodPost, "/clients/availability", strings.NewReader(body))
		if err := decodeJSON(httptest.NewRecorder(), r, &request); err != nil || request.Available == nil {
			t.Fatalf("rejected valid availability %q: %v", body, err)
		}
	}
	for _, body := range []string{"null", `{}`, `{"capabilities":null}`, `{"capabilities":-1}`, `{"capabilities":1.5}`, `{"capabilities":8}`, `{"capabilities":4294967295}`, `{"capabilities":0,"kind":"host"}`, `{"capabilities":0} {}`} {
		var request models.ClientCapabilitiesRequest
		r := httptest.NewRequest(http.MethodPatch, "/clients/capabilities", strings.NewReader(body))
		if err := decodeJSON(httptest.NewRecorder(), r, &request); err == nil && request.Capabilities != nil && request.Capabilities.Valid() {
			t.Fatalf("accepted invalid capabilities %q", body)
		}
	}
}
