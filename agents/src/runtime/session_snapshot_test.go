package runtime

import (
	"testing"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/models"
)

func TestSessionSnapshotRevisionAndIsolation(t *testing.T) {
	r := NewSessionRegistry()
	check := func(want uint64, count int) {
		t.Helper()
		revision, sessions := r.Snapshot()
		if revision != want || len(sessions) != count || sessions == nil {
			t.Fatalf("snapshot = %d %+v; want %d / %d", revision, sessions, want, count)
		}
	}
	check(0, 0)
	owner := uuid.New()
	s := r.Register(owner, "public-host", "pi")
	check(1, 1)
	_, copy := r.Snapshot()
	copy[0].Agent = "changed"
	_, current := r.Snapshot()
	if current[0].Agent != "pi" {
		t.Fatal("snapshot aliases registry")
	}
	for i, update := range []string{"working", "working", "completed", "completed", "needs_input"} {
		if _, err := r.UpdateState(owner, s.ID, update); err != nil {
			t.Fatal(err)
		}
		check(uint64(i+2), 1)
	}
	_, _ = r.UpdateState(owner, s.ID, "idle")
	_, _ = r.UpdateState(uuid.New(), s.ID, "working")
	if r.Unregister(uuid.New(), s.ID) {
		t.Fatal("foreign removal")
	}
	check(6, 1)
	lease, err := r.Attach(owner, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.UpdateAttachedState(owner, s.ID, lease, "working"); err != nil {
		t.Fatal(err)
	}
	check(7, 1)
	actions := []models.Action{{ID: "reply", Kind: "reply_text"}}
	if _, _, err := r.CreateRequest(owner, s.ID, lease, "q", "?", actions); err != nil {
		t.Fatal(err)
	}
	check(8, 1)
	_, _ = r.UpdateAttachedState(owner, s.ID, nil, "working")
	_, _, _ = r.CreateRequest(owner, s.ID, lease, "q", "?", actions)
	_, _, _ = r.CreateRequest(owner, s.ID, lease, "invalid", "", actions)
	lease.Release()
	_, _ = r.UpdateAttachedState(owner, s.ID, lease, "working")
	check(8, 1)
	if !r.Unregister(owner, s.ID) || r.Unregister(owner, s.ID) {
		t.Fatal("removal must succeed exactly once")
	}
	check(9, 0)
}

func TestObserverEligibilityAndSnapshotIsolation(t *testing.T) {
	candidates := []DestinationCandidate{
		{ClientID: "unavailable", Connected: true, Capabilities: models.CanShowHistory | models.CanNotify | models.CanGiveAction},
		{ClientID: "selected", Connected: true, Available: true, Capabilities: models.CanShowHistory | models.CanNotify | models.CanGiveAction},
		{ClientID: "disconnected", Available: true, Capabilities: models.CanShowHistory},
		{ClientID: "observer", Connected: true, Available: true, Capabilities: models.CanShowHistory},
	}
	s := SelectClientDestinations(candidates)
	if s.NotificationClientID != "selected" || s.ActionClientID != "selected" || len(s.ObserverClientIDs) != 3 || s.ObserverClientIDs[0] != "unavailable" || s.ObserverClientIDs[2] != "observer" {
		t.Fatalf("wrong independent eligibility: %+v", s)
	}
	d := &ClientDestinations{}
	d.Replace(s)
	s.ObserverClientIDs[0] = "mutated input"
	copy := d.Current()
	copy.ObserverClientIDs[1] = "mutated output"
	if got := d.Current(); got.ObserverClientIDs[0] != "unavailable" || got.ObserverClientIDs[1] != "selected" {
		t.Fatalf("observer snapshot aliases: %+v", got)
	}
}

func TestHostNamesSnapshotIsolation(t *testing.T) {
	r := NewHostRegistry()
	h := r.EnsureHost(uuid.New(), "workstation")
	copy := r.NamesSnapshot()
	if copy[h.ID] != "workstation" || len(copy) != 1 {
		t.Fatalf("names not keyed by runtime ID: %+v", copy)
	}
	copy[h.ID] = "changed"
	if r.NamesSnapshot()[h.ID] != "workstation" {
		t.Fatal("names snapshot aliases registry")
	}
}
