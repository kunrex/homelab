package runtime

import (
	"reflect"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/models"
)

func TestSelectClientDestinations(t *testing.T) {
	notify := DestinationCandidate{ClientID: "notify", Capabilities: models.CanNotify, Available: true, Connected: true}
	action := DestinationCandidate{ClientID: "action", Capabilities: models.CanGiveAction, Available: true, Connected: true}
	both := DestinationCandidate{ClientID: "both", Capabilities: models.CanNotify | models.CanGiveAction, Available: true, Connected: true}
	history := DestinationCandidate{ClientID: "history", Capabilities: models.CanShowHistory, Available: true, Connected: true}
	unavailable, disconnected := both, both
	unavailable.Available = false
	disconnected.Connected = false
	for _, tt := range []struct {
		name       string
		candidates []DestinationCandidate
		want       DestinationSnapshot
	}{
		{"independent roles", []DestinationCandidate{history, notify, action, both}, DestinationSnapshot{"notify", "action"}},
		{"action first", []DestinationCandidate{action, notify, both}, DestinationSnapshot{"notify", "action"}},
		{"reordered same device", []DestinationCandidate{both, notify, action}, DestinationSnapshot{"both", "both"}},
		{"availability and connection required", []DestinationCandidate{unavailable, disconnected, notify}, DestinationSnapshot{NotificationClientID: "notify"}},
		{"action without notify", []DestinationCandidate{history, action}, DestinationSnapshot{ActionClientID: "action"}},
		{"history never eligible", []DestinationCandidate{history}, DestinationSnapshot{}},
		{"empty", nil, DestinationSnapshot{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := append([]DestinationCandidate(nil), tt.candidates...)
			if got := SelectClientDestinations(tt.candidates); got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
			if !reflect.DeepEqual(before, tt.candidates) {
				t.Fatal("selection mutated inputs")
			}
		})
	}
}

func TestClientDestinationsAtomicPair(t *testing.T) {
	var destinations ClientDestinations
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 1000 {
				destinations.Select([]DestinationCandidate{{ClientID: "one", Capabilities: models.CanNotify | models.CanGiveAction, Available: true, Connected: true}})
				destinations.Replace(DestinationSnapshot{"two", "two"})
				current := destinations.Current()
				if current.NotificationClientID != current.ActionClientID {
					t.Errorf("torn pair: %+v", current)
				}
			}
		})
	}
	wg.Wait()
}

func TestClientRegistrySnapshotCopy(t *testing.T) {
	registry := NewClientRegistry()
	id := uuid.New()
	client := registry.ReportAvailability(id, "client", models.CanNotify, true)
	snapshot := registry.Snapshot()
	if snapshot[id] != (ClientSnapshot{ClientID: client.ID, Available: true}) {
		t.Fatalf("wrong join key or value: %+v", snapshot)
	}
	delete(snapshot, id)
	if len(registry.Snapshot()) != 1 {
		t.Fatal("snapshot aliases registry")
	}
	snapshot = registry.Snapshot()
	registry.ReportAvailability(id, "client", 0, false)
	if !snapshot[id].Available || registry.Snapshot()[id].Available {
		t.Fatal("snapshot changed with registry")
	}
}
