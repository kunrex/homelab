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
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

func TestSessionViewsIntegration(t *testing.T) {
	pool := integrationPool(t)
	store := persistance.NewDeviceStore(pool)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	enroll := func(name string, kind models.DeviceKind, caps models.Capabilities) string {
		t.Helper()
		credential := uuid.NewString()
		if err := store.Enroll(ctx, name, kind, caps, auth.HashCredential(credential)); err != nil {
			t.Fatal(err)
		}

		return credential
	}
	host := enroll("workstation", models.DeviceHost, 0)
	client := enroll("history", models.DeviceClient, models.CanShowHistory)
	clients := runtime.NewClientRegistry()
	frontends := transports.NewClientManager()
	defer frontends.Close()
	server := httptest.NewServer(newIntegrationRouter(store, runtime.NewHostRegistry(), clients, runtime.NewSessionRegistry(), nil, frontends, ""))
	defer server.Close()
	defer cancel()
	request := func(method, path, body, credential string, status int) []byte {
		t.Helper()
		r, _ := http.NewRequestWithContext(ctx, method, server.URL+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+credential)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != status {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}

		return data
	}
	r, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/clients/events", nil)
	r.Header.Set("Authorization", "Bearer "+client)
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	reader := bufio.NewReader(res.Body)
	readEvent := func() (string, []byte) {
		t.Helper()
		event, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		data, _ := reader.ReadString('\n')
		_, _ = reader.ReadString('\n')

		return strings.TrimSpace(strings.TrimPrefix(event, "event: ")), []byte(strings.TrimPrefix(data, "data: "))
	}
	event, data := readEvent()
	var connected models.ClientConnectedEvent
	if event != "connected" || json.Unmarshal(data, &connected) != nil {
		t.Fatalf("handshake: %s %s", event, data)
	}
	readSnapshot := func(revision uint64, state models.AgentState) {
		t.Helper()
		event, data := readEvent()
		var snapshot models.SessionsSnapshot
		if event != "sessions_snapshot" || json.Unmarshal(data, &snapshot) != nil || snapshot.Revision != revision {
			t.Fatalf("snapshot: %s %s; want revision %d", event, data, revision)
		}
		if state == "" {
			if snapshot.Hosts == nil || len(snapshot.Hosts) != 0 {
				t.Fatalf("expected empty inventory: %s", data)
			}
		} else if len(snapshot.Hosts) != 1 || snapshot.Hosts[0].Name != "workstation" || len(snapshot.Hosts[0].Sessions) != 1 || snapshot.Hosts[0].Sessions[0].State != state {
			t.Fatalf("unexpected inventory: %s", data)
		}
	}
	readSnapshot(0, "")
	// SSE attach alone leaves availability false, but observation still works.
	var session models.SessionResponse
	data = request(http.MethodPost, "/sessions/register", `{"agent":"pi"}`, host, http.StatusCreated)
	if json.Unmarshal(data, &session) != nil {
		t.Fatal("invalid registration response")
	}
	readSnapshot(1, models.StateIdle)
	request(http.MethodPatch, "/sessions/"+session.ID+"/state", `{"state":"working"}`, host, http.StatusOK)
	readSnapshot(2, models.StateWorking)
	request(http.MethodPatch, "/sessions/"+session.ID+"/state", `{"state":"completed"}`, host, http.StatusOK)
	readSnapshot(3, models.StateIdle)
	request(http.MethodPatch, "/clients/capabilities", `{"capabilities":0}`, client, http.StatusOK)
	request(http.MethodPatch, "/sessions/"+session.ID+"/state", `{"state":"working"}`, host, http.StatusOK)
	// A marker behind all queued events proves revocation stops future inventory.
	if err := frontends.Send(connected.ClientID, "marker", struct{}{}); err != nil {
		t.Fatal(err)
	}
	if event, _ := readEvent(); event != "marker" {
		t.Fatalf("revoked client received %s", event)
	}
	request(http.MethodPatch, "/clients/capabilities", `{"capabilities":2}`, client, http.StatusOK)
	readSnapshot(4, models.StateWorking) // Grant on an existing stream supplies current inventory.
	request(http.MethodDelete, "/sessions/"+session.ID, "", host, http.StatusNoContent)
	readSnapshot(5, "")
	request(http.MethodGet, "/sessions", "", client, http.StatusNotFound)
}
