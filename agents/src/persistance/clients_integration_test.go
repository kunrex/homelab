package persistance_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/routes"
	"github.com/kunrex/homelab/agents/src/runtime"
)

func TestClientEndpointsIntegration(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	store := persistance.NewDeviceStore(pool)
	handler := routes.New(store, runtime.NewHostRegistry(), runtime.NewClientRegistry(), runtime.NewSessionRegistry(), nil, nil, "")
	request := func(h http.Handler, method, path, body, credential string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if credential != "" {
			r.Header.Set("Authorization", "Bearer "+credential)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("%s %s: got %d %s, want %d", method, path, w.Code, w.Body.String(), status)
		}

		return w
	}
	enroll := func(path, body string) string {
		t.Helper()
		w := request(handler, http.MethodPost, path, body, "", http.StatusCreated)
		var response map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || len(response) != 1 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("enrollment must return only an uncacheable credential")
		}
		id, err := uuid.Parse(response["credential"])
		if err != nil || id.Version() != 4 {
			t.Fatal("credential is not UUIDv4")
		}

		return response["credential"]
	}
	first := enroll("/clients/register", `{"name":" notch ","capabilities":3}`)
	second := enroll("/clients/register", `{"name":"notch","capabilities":0}`)
	host := enroll("/hosts/register", `{"name":"notch"}`)
	if first == second || first == host {
		t.Fatal("duplicate names reused credentials")
	}
	before, err := store.Authenticate(ctx, auth.HashCredential(first))
	if err != nil || before.Kind != models.DeviceClient || before.Capabilities != 3 || before.Name != "notch" {
		t.Fatalf("unexpected enrollment: %+v, %v", before, err)
	}
	var createdAt time.Time
	var storedHash []byte
	if err := pool.QueryRow(ctx, "SELECT created_at, credential_hash FROM devices WHERE id = $1", before.ID).Scan(&createdAt, &storedHash); err != nil {
		t.Fatal(err)
	}
	hash := auth.HashCredential(first)
	if !bytes.Equal(storedHash, hash[:]) || bytes.Equal(storedHash, []byte(first)) {
		t.Fatal("credential not stored as hash")
	}
	availability := func(h http.Handler, credential, body string) models.ClientAvailabilityResponse {
		t.Helper()
		w := request(h, http.MethodPost, "/clients/availability", body, credential, http.StatusOK)
		var response models.ClientAvailabilityResponse
		var fields map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(w.Body.Bytes(), &fields); err != nil || len(fields) != 4 {
			t.Fatal("availability exposed unexpected fields")
		}
		if response.ID == before.ID.String() || strings.Contains(w.Body.String(), credential) {
			t.Fatal("availability leaked persistent identity or credential")
		}

		return response
	}
	// A capability-only request works before first availability and returns no runtime identity.
	w := request(handler, http.MethodPatch, "/clients/capabilities", `{"capabilities":4}`, first, http.StatusOK)
	if strings.TrimSpace(w.Body.String()) != `{"capabilities":4}` {
		t.Fatalf("unexpected replacement response: %s", w.Body.String())
	}
	a := availability(handler, first, `{"available":false}`)
	b := availability(handler, second, `{"available":true}`)
	id, err := uuid.Parse(a.ID)
	if err != nil || id.Version() != 4 || a.ID == b.ID || a.Available || !b.Available || a.Capabilities != 4 || a.Name != "notch" {
		t.Fatal("unexpected runtime identity, availability, or replacement bitmap")
	}
	for _, body := range []string{`{"available":true}`, `{"available":false}`} {
		if current := availability(handler, first, body); current.ID != a.ID {
			t.Fatal("availability toggles changed runtime identity")
		}
	}
	// Replacing with zero removes all flags and leaves persistent and public identities intact.
	request(handler, http.MethodPatch, "/clients/capabilities", `{"capabilities":0}`, first, http.StatusOK)
	after, err := store.Authenticate(ctx, hash)
	if err != nil || after.ID != before.ID || after.Name != before.Name || after.Kind != before.Kind || after.Capabilities != 0 {
		t.Fatal("replacement changed enrollment or failed to remove flags")
	}
	var afterTime time.Time
	if err := pool.QueryRow(ctx, "SELECT created_at FROM devices WHERE id = $1", before.ID).Scan(&afterTime); err != nil || !afterTime.Equal(createdAt) {
		t.Fatal("replacement changed creation timestamp")
	}
	if current := availability(handler, first, `{"available":false}`); current.ID != a.ID || current.Capabilities != 0 || current.Available {
		t.Fatal("replacement changed runtime identity or failed to expose new flags")
	}
	if current := availability(handler, second, `{"available":true}`); current.ID != b.ID || current.Capabilities != 0 || !current.Available {
		t.Fatal("one client modified another")
	}
	for _, body := range []string{"", "null", "[]", `{}`, `{"available":null}`, `{"available":1}`, `{"available":true,"id":"forged"}`, `{"available":false} {}`, `{"available":false}` + strings.Repeat(" ", 4096)} {
		request(handler, http.MethodPost, "/clients/availability", body, first, http.StatusBadRequest)
	}
	for _, body := range []string{"", "null", `{}`, `{"capabilities":null}`, `{"capabilities":-1}`, `{"capabilities":1.5}`, `{"capabilities":8}`, `{"capabilities":4294967296}`, `{"capabilities":0,"kind":"host"}`, `{"capabilities":0,"id":"forged"}`, `{"capabilities":0} {}`} {
		request(handler, http.MethodPatch, "/clients/capabilities", body, first, http.StatusBadRequest)
	}
	for _, credential := range []string{"", "invalid", uuid.NewString(), host} {
		request(handler, http.MethodPost, "/clients/availability", "not json", credential, http.StatusUnauthorized)
		request(handler, http.MethodPatch, "/clients/capabilities", "not json", credential, http.StatusUnauthorized)
	}
	request(handler, http.MethodPost, "/hosts/activity", `{"active":true}`, first, http.StatusUnauthorized)
	request(handler, http.MethodPost, "/hosts/activity", `{"active":true}`, second, http.StatusUnauthorized)
	request(handler, http.MethodPost, "/hosts/activity", `{"active":true}`, host, http.StatusOK)
	// Every request rechecks the persisted role, not just credential syntax.
	if _, err := pool.Exec(ctx, "UPDATE devices SET kind = 'host' WHERE id = $1", before.ID); err != nil {
		t.Fatal(err)
	}
	request(handler, http.MethodPatch, "/clients/capabilities", `{"capabilities":1}`, first, http.StatusUnauthorized)
	if _, err := pool.Exec(ctx, "UPDATE devices SET kind = 'client' WHERE id = $1", before.ID); err != nil {
		t.Fatal(err)
	}
	request(handler, http.MethodPatch, "/clients/capabilities", `{"capabilities":2}`, first, http.StatusOK)
	restarted := routes.New(persistance.NewDeviceStore(pool), runtime.NewHostRegistry(), runtime.NewClientRegistry(), runtime.NewSessionRegistry(), nil, nil, "")
	if current := availability(restarted, first, `{"available":false}`); current.ID == a.ID || current.Available || current.Capabilities != models.CanShowHistory {
		t.Fatal("restart retained runtime state or lost persistent capabilities")
	}
	if _, err := pool.Exec(ctx, "DELETE FROM devices WHERE id = $1", before.ID); err != nil {
		t.Fatal(err)
	}
	request(handler, http.MethodPost, "/clients/availability", `{"available":true}`, first, http.StatusUnauthorized)
	request(handler, http.MethodPatch, "/clients/capabilities", `{"capabilities":1}`, first, http.StatusUnauthorized)
	pool.Close()
	for _, endpoint := range []struct{ method, path, body string }{
		{http.MethodPost, "/clients/availability", `{"available":true}`},
		{http.MethodPatch, "/clients/capabilities", `{"capabilities":1}`},
	} {
		w := request(handler, endpoint.method, endpoint.path, endpoint.body, second, http.StatusServiceUnavailable)
		if strings.Contains(w.Body.String(), second) || strings.Contains(w.Body.String(), "pool") {
			t.Fatal("authentication error leaked details")
		}
	}
	request(handler, http.MethodPost, "/clients/register", `{"name":"ok","capabilities":0}`, "", http.StatusInternalServerError)
}
