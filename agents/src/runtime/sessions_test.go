package runtime

import (
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/models"
)

func TestSessionRegistryOwnershipAndLifecycle(t *testing.T) {
	registry := NewSessionRegistry()
	owner, other := uuid.New(), uuid.New()
	hostID := uuid.NewString()
	before := time.Now().UTC()
	first := registry.Register(owner, hostID, "pi")
	second := registry.Register(owner, hostID, "pi")
	foreign := registry.Register(other, uuid.NewString(), "pi")
	after := time.Now().UTC()
	for _, session := range []models.Session{first, second, foreign} {
		id, err := uuid.Parse(session.ID)
		if err != nil || id.Version() != 4 || session.Agent != "pi" || session.State != models.StateIdle || session.Summary != "" || session.UpdatedAt.Before(before) || session.UpdatedAt.After(after) || session.UpdatedAt.Location() != time.UTC {
			t.Fatalf("unexpected initial session: %+v", session)
		}
	}
	if first.ID == second.ID || first.ID == foreign.ID || first.HostID != hostID || second.HostID != hostID {
		t.Fatal("sessions did not receive distinct identities and the supplied runtime host ID")
	}
	if registry.Unregister(other, first.ID) || registry.Unregister(owner, uuid.NewString()) || registry.Unregister(owner, foreign.ID) {
		t.Fatal("absent or wrong-owner removal succeeded")
	}
	if len(registry.sessions) != 3 {
		t.Fatal("failed removal modified sessions")
	}
	// Returned values do not expose mutable registry entries.
	copy := first
	copy.Agent = "changed"
	if registry.sessions[first.ID].session.Agent != "pi" {
		t.Fatal("returned session changed stored data")
	}
	if !registry.Unregister(owner, first.ID) || registry.Unregister(owner, first.ID) || !registry.Unregister(other, foreign.ID) {
		t.Fatal("removal must succeed exactly once for the owner")
	}
	if restarted := NewSessionRegistry(); restarted.Unregister(owner, second.ID) || len(restarted.sessions) != 0 {
		t.Fatal("new registry retained sessions")
	}
}

func TestSessionRegistryConcurrentRegistrationAndRemoval(t *testing.T) {
	registry := NewSessionRegistry()
	owner, other := uuid.New(), uuid.New()
	var wg sync.WaitGroup
	ids := make(chan string, 100)
	for range 100 {
		wg.Go(func() {
			session := registry.Register(owner, "runtime-host", "pi")
			ids <- session.ID
			if registry.Unregister(other, session.ID) {
				t.Error("wrong owner removed a session")
			}
			var removals sync.WaitGroup
			results := make(chan bool, 2)
			for range 2 {
				removals.Go(func() { results <- registry.Unregister(owner, session.ID) })
			}
			removals.Wait()
			if first, second := <-results, <-results; first == second {
				t.Error("concurrent removal did not succeed exactly once")
			}
		})
	}
	wg.Wait()
	close(ids)
	seen := make(map[string]bool)
	for id := range ids {
		if seen[id] {
			t.Fatal("duplicate registration ID")
		}
		seen[id] = true
	}
	if len(seen) != 100 || len(registry.sessions) != 0 {
		t.Fatal("concurrent registrations/removals lost entries")
	}
}
