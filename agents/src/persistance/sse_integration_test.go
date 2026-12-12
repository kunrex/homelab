package persistance_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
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
	"github.com/kunrex/homelab/agents/src/transports"
)

func TestClientEventsIntegration(t *testing.T) {
	pool := integrationPool(t)
	store := persistance.NewDeviceStore(pool)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	enroll := func(kind models.DeviceKind) string {
		t.Helper()
		credential := uuid.NewString()
		if err := store.Enroll(ctx, "SSE device", kind, 0, auth.HashCredential(credential)); err != nil {
			t.Fatal(err)
		}

		return credential
	}
	client, host := enroll(models.DeviceClient), enroll(models.DeviceHost)
	clients := runtime.NewClientRegistry()
	manager := transports.NewClientManager()
	defer manager.Close()
	server := httptest.NewServer(routes.New(store, runtime.NewHostRegistry(), clients, runtime.NewSessionRegistry(), nil, manager, ""))
	defer server.Close()
	defer manager.Close()
	get := func(headers []string) *http.Response {
		t.Helper()
		r, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/clients/events?client_id=forged", nil)
		for _, header := range headers {
			r.Header.Add("Authorization", header)
		}
		response, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}

		return response
	}
	for _, headers := range [][]string{nil, {"Bearer invalid"}, {"Bearer " + uuid.NewString()}, {"Bearer " + host}, {"Bearer " + client, "Bearer " + client}} {
		response := get(headers)
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if response.StatusCode != http.StatusUnauthorized || string(body) != "{\"error\":\"invalid client credential\"}\n" {
			t.Fatalf("authentication: %d %s", response.StatusCode, body)
		}
	}
	connect := func() (*http.Response, *bufio.Reader, string) {
		t.Helper()
		response := get([]string{"Bearer " + client})
		if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" {
			t.Fatalf("SSE status/headers: %d %v", response.StatusCode, response.Header)
		}
		reader := bufio.NewReader(response.Body)
		event, _ := reader.ReadString('\n')
		data, _ := reader.ReadString('\n')
		reader.ReadString('\n')
		var connected models.ClientConnectedEvent
		if event != "event: connected\n" || json.Unmarshal([]byte(strings.TrimPrefix(data, "data: ")), &connected) != nil || connected.ClientID == "" || connected.ClientID == "forged" || strings.Contains(data, client) {
			t.Fatalf("handshake: %s %s", event, data)
		}

		return response, reader, connected.ClientID
	}
	response, reader, id := connect()
	defer response.Body.Close()
	identity, err := auth.AuthenticateClient(ctx, store, "Bearer "+client)
	if err != nil {
		t.Fatal(err)
	}
	if ensured := identity.EnsureClient(clients); ensured.ID != id || ensured.Available {
		t.Fatalf("first attach changed availability: %+v", ensured)
	}
	identity.ReportAvailability(clients, true)
	second, _, secondID := connect()
	defer second.Body.Close()
	if secondID != id || !identity.EnsureClient(clients).Available {
		t.Fatal("second attach changed identity or availability")
	}
	if err := manager.Send(id, "semantic", map[string]string{"message": "hello"}); err != nil {
		t.Fatal(err)
	}
	if event, _ := reader.ReadString('\n'); event != "event: semantic\n" {
		t.Fatalf("outbound event: %q", event)
	}
	pool.Close()
	unavailable := get([]string{"Bearer " + client})
	body, _ := io.ReadAll(unavailable.Body)
	unavailable.Body.Close()
	if unavailable.StatusCode != http.StatusServiceUnavailable || string(body) != "{\"error\":\"client authentication unavailable\"}\n" {
		t.Fatalf("database failure must be generic: %d %s", unavailable.StatusCode, body)
	}
}
