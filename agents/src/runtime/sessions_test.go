package runtime

import (
	"errors"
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

func TestSessionStateUpdates(t *testing.T) {
	registry := NewSessionRegistry()
	owner := uuid.New()
	initial := registry.Register(owner, "runtime-host", "pi")
	// Nonempty summary must also survive every update.
	entry := registry.sessions[initial.ID]
	entry.session.Summary = "existing summary"
	registry.sessions[initial.ID] = entry
	previous := entry.session
	for _, update := range []struct {
		input string
		want  models.AgentState
	}{{"working", models.StateWorking}, {"needs_input", models.StateNeedsInput}, {"completed", models.StateIdle}, {"completed", models.StateIdle}} {
		// Allow the wall clock to advance even on systems with microsecond precision.
		time.Sleep(time.Millisecond)
		before := time.Now().UTC()
		got, err := registry.UpdateState(owner, initial.ID, update.input)
		if err != nil || got.State != update.want || got.UpdatedAt.Before(before) || got.UpdatedAt.After(time.Now().UTC()) || got.UpdatedAt.Location() != time.UTC || !got.UpdatedAt.After(previous.UpdatedAt) {
			t.Fatalf("update %q: %+v, %v", update.input, got, err)
		}
		preserved := got
		preserved.State, preserved.UpdatedAt = previous.State, previous.UpdatedAt
		if preserved != previous || registry.sessions[initial.ID].session != got {
			t.Fatal("update changed identity/summary or did not store the response")
		}
		previous = got
	}
	for _, update := range []string{"", "idle", "paused", "needs_action", "unknown", " working", "Completed"} {
		if _, err := registry.UpdateState(owner, initial.ID, update); !errors.Is(err, ErrInvalidSessionState) || registry.sessions[initial.ID].session != previous {
			t.Fatalf("invalid update %q changed session or returned %v", update, err)
		}
	}
	for _, target := range []struct {
		owner uuid.UUID
		id    string
	}{{uuid.New(), initial.ID}, {owner, uuid.NewString()}} {
		if _, err := registry.UpdateState(target.owner, target.id, "working"); !errors.Is(err, ErrSessionNotFound) || registry.sessions[initial.ID].session != previous {
			t.Fatal("missing/foreign update must return not found without mutation")
		}
	}
	registry.Unregister(owner, initial.ID)
	if _, err := registry.UpdateState(owner, initial.ID, "working"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatal("deleted session was updated")
	}
}

func TestSessionConcurrentUpdatesAndRemoval(t *testing.T) {
	registry := NewSessionRegistry()
	owner, other := uuid.New(), uuid.New()
	session := registry.Register(owner, "host", "pi")
	var wg sync.WaitGroup
	for range 100 {
		for _, update := range []string{"working", "completed", "needs_input"} {
			wg.Go(func() {
				if _, err := registry.UpdateState(owner, session.ID, update); err != nil && !errors.Is(err, ErrSessionNotFound) {
					t.Errorf("concurrent update: %v", err)
				}
				if _, err := registry.UpdateState(other, session.ID, update); !errors.Is(err, ErrSessionNotFound) {
					t.Error("foreign update succeeded")
				}
			})
		}
		wg.Go(func() { registry.Unregister(owner, session.ID) })
	}
	wg.Wait()
	if len(registry.sessions) != 0 {
		t.Fatal("updates resurrected deleted session")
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
