package transports

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestClientManagerLifecycleChanges(t *testing.T) {
	manager := NewClientManager()
	var snapshots []map[string]bool
	manager.SetChangeHandler(func() {
		// Taking another snapshot proves the hook runs outside the lock.
		snapshots = append(snapshots, manager.ConnectedClientIDs())
	})
	first, _ := manager.Subscribe("one")
	second, _ := manager.Subscribe("one")
	other, _ := manager.Subscribe("two")
	first.Close()
	if len(snapshots) != 2 {
		t.Fatalf("non-last disconnect notified: %v", snapshots)
	}
	second.Close()
	second.Close()
	other.Close()
	manager.Close()
	manager.Close()
	want := []map[string]bool{{"one": true}, {"one": true, "two": true}, {"two": true}, {}, {}}
	if !reflect.DeepEqual(snapshots, want) {
		t.Fatalf("got %v, want %v", snapshots, want)
	}
}

func TestClientManagerSlowEvictionLifecycle(t *testing.T) {
	manager := NewClientManager()
	defer manager.Close()
	changes := 0
	manager.SetChangeHandler(func() {
		changes++
		manager.ConnectedClientIDs()
	})
	slow, _ := manager.Subscribe("client")
	for range clientQueueSize {
		if err := manager.Send("client", "test", nil); err != nil {
			t.Fatal(err)
		}
	}
	healthy, _ := manager.Subscribe("client")
	if err := manager.Send("client", "test", nil); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("eviction: %v", err)
	}
	if changes != 1 || !manager.ConnectedClientIDs()["client"] {
		t.Fatal("evicting one subscription disconnected the client")
	}
	slow.Close()
	for range clientQueueSize - 1 {
		_ = manager.Send("client", "test", nil)
	}
	if err := manager.Send("client", "test", nil); !errors.Is(err, ErrQueueFull) || changes != 2 || len(manager.ConnectedClientIDs()) != 0 {
		t.Fatalf("last eviction failed: %v, changes %d", err, changes)
	}
	healthy.Close()
}

type failedClientWriter struct{ *httptest.ResponseRecorder }

func (w failedClientWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestClientFailedHandshakeRemovesConnection(t *testing.T) {
	manager := NewClientManager()
	defer manager.Close()
	changes := 0
	manager.SetChangeHandler(func() {
		changes++
		manager.ConnectedClientIDs()
	})
	subscription, _ := manager.Subscribe("client")
	var writer http.ResponseWriter = failedClientWriter{httptest.NewRecorder()}
	if err := subscription.Serve(context.Background(), writer); err == nil {
		t.Fatal("expected initial write failure")
	}
	if changes != 2 || len(manager.ConnectedClientIDs()) != 0 {
		t.Fatal("failed handshake left client connected")
	}
}
