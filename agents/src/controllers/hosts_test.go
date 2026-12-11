package controllers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/runtime"
)

func TestHostRegistrationInvalidPayloads(t *testing.T) {
	handler := http.HandlerFunc(NewHostController(nil, runtime.NewHostRegistry()).RegisterHost)
	for _, body := range []string{"", "{", "null", "[]", `{}`, `{"name":null}`, `{"name":"  "}`, `{"name":true}`, `{"name":"ok"} {}`, `{"name":"ok","id":"forged"}`} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/hosts/register", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest || w.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("body %q: got %d %s", body, w.Code, w.Body.String())
		}
		var response models.ErrorResponse
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Error != "a nonempty name is required" {
			t.Fatalf("unexpected error response: %s", w.Body.String())
		}
	}
}

func TestHostRegistrationRejectsOversizedBodies(t *testing.T) {
	handler := http.HandlerFunc(NewHostController(nil, runtime.NewHostRegistry()).RegisterHost)
	for _, body := range []string{`{"name":"` + strings.Repeat("x", 4096) + `"}`, `{"name":"ok"} ["` + strings.Repeat("x", 4096) + `"]`} {
		t.Run(body[:15], func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/hosts/register", strings.NewReader(body))
			r.ContentLength = -1 // Enforce the limit even without a declared length.
			r.TransferEncoding = []string{"chunked"}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", w.Code, http.StatusBadRequest)
			}
		})
	}
}

func TestHostActivityAuthenticatesBeforePayload(t *testing.T) {
	handler := http.HandlerFunc(NewHostController(nil, runtime.NewHostRegistry()).ReportActivity)
	for _, header := range []string{"", "Basic foo", "Bearer invalid"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/hosts/activity", strings.NewReader("not json"))
		if header != "" {
			r.Header.Set("Authorization", header)
		}
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized || w.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("header %q: got %d %s", header, w.Code, w.Body.String())
		}
	}
	// Duplicate headers must be rejected before any database lookup, even with valid syntax.
	r := httptest.NewRequest(http.MethodPost, "/hosts/activity", strings.NewReader(`{"active":true}`))
	for range 2 {
		r.Header.Add("Authorization", "Bearer d9428888-122b-4aab-8e96-123456789abc")
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("duplicate Authorization status = %d", w.Code)
	}
}
