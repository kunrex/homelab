package persistance_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/routes"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

func TestAgentSocketEndpointsIntegration(t *testing.T) {
	pool := integrationPool(t)
	store := persistance.NewDeviceStore(pool)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	enroll := func(kind models.DeviceKind) string {
		t.Helper()
		credential := uuid.NewString()
		if err := store.Enroll(ctx, "socket device", kind, 0, auth.HashCredential(credential)); err != nil {
			t.Fatal(err)
		}

		return credential
	}
	owner, foreign, client := enroll(models.DeviceHost), enroll(models.DeviceHost), enroll(models.DeviceClient)
	sessions := runtime.NewSessionRegistry()
	hosts := runtime.NewHostRegistry()
	identity, err := auth.AuthenticateHost(ctx, store, "Bearer "+owner)
	if err != nil {
		t.Fatal(err)
	}
	session := identity.RegisterSession(hosts, sessions, "pi")
	manager := transports.NewAgentManager(sessions)
	defer manager.Close()
	server := httptest.NewServer(routes.New(store, hosts, runtime.NewClientRegistry(), sessions, manager, nil, ""))
	defer server.Close()
	base := "ws" + strings.TrimPrefix(server.URL, "http")
	path := "/sessions/" + session.ID + "/ws"
	dial := func(path, credential string) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, base+path, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + credential}}})
	}
	rejected := func(path, credential string, status int) {
		t.Helper()
		conn, response, err := dial(path, credential)
		if conn != nil {
			conn.CloseNow()
		}
		if err == nil || response == nil || response.StatusCode != status {
			t.Fatalf("expected rejection %d, got response %v, error %v", status, response, err)
		}
		if response.Header.Get("Content-Type") != "application/json" {
			t.Fatal("pre-upgrade rejection must be JSON")
		}
	}
	for _, credential := range []string{"invalid", uuid.NewString(), client} {
		rejected("/sessions/invalid/ws", credential, http.StatusUnauthorized)
	}
	rejected("/sessions/invalid/ws", owner, http.StatusBadRequest)
	rejected("/sessions/"+uuid.NewString()+"/ws", owner, http.StatusNotFound)
	rejected(path, foreign, http.StatusNotFound)
	conn, response, err := dial(path, owner)
	if err != nil || response.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade failed: %v", err)
	}
	defer conn.CloseNow()
	rejected(path, owner, http.StatusConflict)
	for _, body := range []string{`{"id":"one","type":"state_update","state":"working"}`, `{"id":"two","type":"state_update","state":"needs_input"}`, `{"id":"final","type":"completed"}`} {
		if err := conn.Write(ctx, websocket.MessageText, []byte(body)); err != nil {
			t.Fatal(err)
		}
		_, data, err := conn.Read(ctx)
		var ack models.AgentSocketAck
		if err != nil || json.Unmarshal(data, &ack) != nil || ack.Type != "ack" || ack.Session.ID != session.ID || strings.Contains(string(data), owner) {
			t.Fatalf("invalid acknowledgement: %s, %v", data, err)
		}
		if ack.ID == "final" && ack.Session.State != models.StateIdle {
			t.Fatal("final acknowledgement did not contain idle snapshot")
		}
	}
	if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("completion close: %v", err)
	}
	// HTTP deletion remains available after socket completion and registration persists.
	r, err := http.NewRequestWithContext(ctx, http.MethodDelete, server.URL+"/sessions/"+session.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+owner)
	deleted, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	deleted.Body.Close()
	if deleted.StatusCode != http.StatusNoContent {
		t.Fatal("completion unregistered the session")
	}
	rejected(path, owner, http.StatusNotFound)
	pool.Close()
	_, unavailable, err := dial("/sessions/invalid/ws", owner)
	if err == nil || unavailable == nil || unavailable.StatusCode != http.StatusServiceUnavailable {
		t.Fatal("database failure must precede ID validation")
	}
	data, err := io.ReadAll(unavailable.Body)
	unavailable.Body.Close()
	if err != nil || string(data) != "{\"error\":\"host authentication unavailable\"}\n" {
		t.Fatalf("database failure must be generic: %s, %v", data, err)
	}
}
