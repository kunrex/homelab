package controllers

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

func TestClientEventsRuntimeIdentityAndBlockingHandler(t *testing.T) {
	clients := runtime.NewClientRegistry()
	manager := transports.NewClientManager()
	defer manager.Close()
	c := NewClientController(nil, clients, manager, nil, nil)
	identity := auth.Identity{}
	finished := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.serveClientEvents(w, r, identity)
		finished <- struct{}{}
	}))
	defer server.Close()
	defer manager.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"?client_id=forged", nil)
	response, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	event, _ := reader.ReadString('\n')
	data, _ := reader.ReadString('\n')
	var connected models.ClientConnectedEvent
	if event != "event: connected\n" || len(data) < 7 || json.Unmarshal([]byte(data[6:]), &connected) != nil || connected.ClientID == "" || connected.ClientID == "forged" {
		t.Fatalf("invalid authenticated handshake: %s %s", event, data)
	}
	client := identity.EnsureClient(clients)
	if client.ID != connected.ClientID || client.Available {
		t.Fatalf("SSE attach changed availability or identity: %+v", client)
	}
	if available := identity.ReportAvailability(clients, true); available.ID != connected.ClientID {
		t.Fatal("availability allocated another identity")
	}
	select {
	case <-finished:
		t.Fatal("controller returned while stream was active")
	default:
	}
	manager.Close()
	select {
	case <-finished:
	case <-ctx.Done():
		t.Fatal("controller did not return on manager shutdown")
	}
	if !identity.EnsureClient(clients).Available {
		t.Fatal("disconnect changed availability")
	}
	// Closed manager rejection is JSON, before SSE headers/data are emitted.
	w := httptest.NewRecorder()
	c.serveClientEvents(w, httptest.NewRequest(http.MethodGet, "/clients/events", nil), identity)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("closed manager response: %d %s", w.Code, w.Body.String())
	}
}
