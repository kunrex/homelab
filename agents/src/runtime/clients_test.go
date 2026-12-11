package runtime

import (
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/models"
)

func TestClientRegistryIdentityAndAvailability(t *testing.T) {
	registry := NewClientRegistry()
	enrollment := uuid.New()
	first := registry.ReportAvailability(enrollment, "notch", models.CanNotify, false)
	id, err := uuid.Parse(first.ID)
	if err != nil || id.Version() != 4 || first.Available || first.Name != "notch" || first.Capabilities != models.CanNotify {
		t.Fatalf("unexpected first unavailable report: %+v", first)
	}
	for _, available := range []bool{true, false, true, true} {
		client := registry.ReportAvailability(enrollment, "notch", models.CanGiveAction, available)
		if client.ID != first.ID || client.Available != available || client.Capabilities != models.CanGiveAction {
			t.Fatalf("availability or capability replacement changed identity: %+v", client)
		}
	}
	if !registry.clients[enrollment].available {
		t.Fatal("availability not retained")
	}
	if other := registry.ReportAvailability(uuid.New(), "notch", 0, true); other.ID == first.ID {
		t.Fatal("duplicate names shared an identity")
	}
	if restarted := NewClientRegistry().ReportAvailability(enrollment, "notch", 0, false); restarted.ID == first.ID || restarted.Available {
		t.Fatal("restart retained runtime identity or availability")
	}
}

func TestClientRegistryConcurrentReports(t *testing.T) {
	registry := NewClientRegistry()
	enrollment := uuid.New()
	var wg sync.WaitGroup
	ids := make(chan string, 100)
	for i := range 100 {
		wg.Go(func() {
			client := registry.ReportAvailability(enrollment, "same name", models.CanNotify, i%2 == 0)
			ids <- client.ID
			registry.ReportAvailability(uuid.New(), "same name", 0, false)
		})
	}
	wg.Wait()
	close(ids)
	var first string
	for id := range ids {
		if first != "" && id != first {
			t.Fatal("concurrent first reports allocated multiple IDs")
		}
		first = id
	}
	if len(registry.clients) != 101 {
		t.Fatalf("got %d entries, want 101", len(registry.clients))
	}
}
