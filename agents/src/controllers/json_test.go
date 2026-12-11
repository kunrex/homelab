package controllers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kunrex/homelab/agents/src/models"
)

func TestDecodeActivity(t *testing.T) {
	for _, body := range []string{"", "{", "null", "[]", `{}`, `{"active":null}`, `{"active":"false"}`, `{"active":false} {}`, `{"active":true,"id":"forged"}`} {
		var request models.HostActivityRequest
		r := httptest.NewRequest(http.MethodPost, "/hosts/activity", strings.NewReader(body))
		if err := decodeJSON(httptest.NewRecorder(), r, &request); err == nil && request.Active != nil {
			t.Fatalf("accepted invalid activity %q", body)
		}
	}
	for _, body := range []string{`{"active":true}`, `{"active":false}`} {
		var request models.HostActivityRequest
		r := httptest.NewRequest(http.MethodPost, "/hosts/activity", strings.NewReader(body))
		if err := decodeJSON(httptest.NewRecorder(), r, &request); err != nil || request.Active == nil {
			t.Fatalf("rejected valid activity %q: %v", body, err)
		}
	}
}

func TestDecodeJSONSizeBoundary(t *testing.T) {
	for _, size := range []int{4095, 4096, 4097} {
		body := `{"active":false}`
		body += strings.Repeat(" ", size-len(body))
		r := httptest.NewRequest(http.MethodPost, "/hosts/activity", strings.NewReader(body))
		r.ContentLength = -1
		var request models.HostActivityRequest
		err := decodeJSON(httptest.NewRecorder(), r, &request)
		if (err == nil) != (size <= 4096) {
			t.Fatalf("size %d: error = %v", size, err)
		}
	}
}

func TestHealth(t *testing.T) {
	w := httptest.NewRecorder()
	Health(w, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if w.Code != http.StatusOK || w.Body.String() != "ok\n" || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("unexpected health response: %d %q", w.Code, w.Body.String())
	}
}
