package runtime

import (
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/models"
)

func TestSessionLeaseLifecycle(t *testing.T) {
	r := NewSessionRegistry()
	owner := uuid.New()
	s := r.Register(owner, "host", "pi")
	s, _ = r.UpdateState(owner, s.ID, "working")
	if _, err := r.Attach(uuid.New(), s.ID); !errors.Is(err, ErrSessionNotFound) {
		t.Fatal("foreign attachment must be hidden")
	}
	first, err := r.Attach(owner, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Attach(owner, s.ID); !errors.Is(err, ErrSessionAttached) {
		t.Fatal("duplicate attachment allowed")
	}
	if _, err := r.Attach(uuid.New(), s.ID); !errors.Is(err, ErrSessionNotFound) {
		t.Fatal("attachment leaked to foreign owner")
	}
	first.Release()
	first.Release()
	<-first.Context.Done()
	second, err := r.Attach(owner, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	first.Release()
	if _, err := r.Attach(owner, s.ID); !errors.Is(err, ErrSessionAttached) {
		t.Fatal("stale release removed the new lease")
	}
	if r.Unregister(uuid.New(), s.ID) || second.Context.Err() != nil {
		t.Fatal("foreign removal cancelled lease")
	}
	if r.sessions[s.ID].session != s {
		t.Fatal("attachment lifecycle changed session")
	}
	if !r.Unregister(owner, s.ID) || second.Context.Err() == nil {
		t.Fatal("removal did not cancel connection")
	}
	second.Release()
	if _, err := r.Attach(owner, s.ID); !errors.Is(err, ErrSessionNotFound) || len(r.attachments) != 0 {
		t.Fatal("removed session retained a reservation")
	}
}

func TestSessionAttachedStateRejectsRetiredReader(t *testing.T) {
	r := NewSessionRegistry()
	owner := uuid.New()
	s := r.Register(owner, "host", "pi")
	first, err := r.Attach(owner, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	first.Release()
	if _, err := r.UpdateAttachedState(owner, s.ID, first, "completed"); !errors.Is(err, ErrSessionNotFound) || r.sessions[s.ID].session != s {
		t.Fatal("released reader changed detached session or timestamp")
	}
	second, err := r.Attach(owner, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Release()
	working, err := r.UpdateAttachedState(owner, s.ID, second, "working")
	if err != nil {
		t.Fatal(err)
	}
	for _, lease := range []*SessionLease{first, nil, {Context: second.Context}} {
		if _, err := r.UpdateAttachedState(owner, s.ID, lease, "completed"); !errors.Is(err, ErrSessionNotFound) || r.sessions[s.ID].session != working {
			t.Fatal("non-authoritative reader changed replacement state or timestamp")
		}
	}
	if _, err := r.UpdateAttachedState(uuid.New(), s.ID, second, "completed"); !errors.Is(err, ErrSessionNotFound) || r.sessions[s.ID].session != working {
		t.Fatal("active lease bypassed enrollment ownership")
	}
	// HTTP updates remain independent of the active attachment.
	if _, err := r.UpdateState(owner, s.ID, "needs_input"); err != nil {
		t.Fatal(err)
	}
	completed, err := r.UpdateAttachedState(owner, s.ID, second, "completed")
	if err != nil || completed.State != models.StateIdle {
		t.Fatalf("active completion: %+v, %v", completed, err)
	}
	// Even a matching pointer must not authorize a cancelled lease.
	r.mu.Lock()
	second.cancel()
	r.mu.Unlock()
	if _, err := r.UpdateAttachedState(owner, s.ID, second, "working"); !errors.Is(err, ErrSessionNotFound) || r.sessions[s.ID].session != completed {
		t.Fatal("cancelled lease changed state or timestamp")
	}
}

func TestSessionAttachedStateConcurrentRelease(t *testing.T) {
	for range 100 {
		r := NewSessionRegistry()
		owner := uuid.New()
		s := r.Register(owner, "host", "pi")
		lease, err := r.Attach(owner, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			<-start
			if _, err := r.UpdateAttachedState(owner, s.ID, lease, "completed"); err != nil && !errors.Is(err, ErrSessionNotFound) {
				t.Errorf("concurrent update: %v", err)
			}
		})
		wg.Go(func() {
			<-start
			lease.Release()
		})
		close(start)
		wg.Wait()
		before := r.sessions[s.ID].session
		if _, err := r.UpdateAttachedState(owner, s.ID, lease, "working"); !errors.Is(err, ErrSessionNotFound) || r.sessions[s.ID].session != before {
			t.Fatal("update after concurrent release changed state or timestamp")
		}
	}
}

func TestSessionLeaseConcurrentExclusiveAttach(t *testing.T) {
	r := NewSessionRegistry()
	owner := uuid.New()
	s := r.Register(owner, "host", "pi")
	start := make(chan struct{})
	results := make(chan *SessionLease, 20)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			<-start
			lease, err := r.Attach(owner, s.ID)
			if err != nil && !errors.Is(err, ErrSessionAttached) {
				t.Errorf("attach: %v", err)
			}
			results <- lease
		})
	}
	close(start)
	wg.Wait()
	close(results)
	winners := 0
	for lease := range results {
		if lease != nil {
			winners++
			lease.Release()
		}
	}
	if winners != 1 {
		t.Fatalf("concurrent attach had %d winners", winners)
	}
}

func TestSessionLeaseConcurrentAttachAndRemoval(t *testing.T) {
	for range 100 {
		r := NewSessionRegistry()
		owner := uuid.New()
		s := r.Register(owner, "host", "pi")
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range 10 {
			wg.Go(func() {
				<-start
				lease, err := r.Attach(owner, s.ID)
				if err == nil {
					<-lease.Context.Done()
					lease.Release()
				} else if !errors.Is(err, ErrSessionNotFound) && !errors.Is(err, ErrSessionAttached) {
					t.Errorf("attach: %v", err)
				}
			})
		}
		wg.Go(func() {
			<-start
			r.Unregister(owner, s.ID)
		})
		close(start)
		wg.Wait()
		if len(r.attachments) != 0 || len(r.sessions) != 0 {
			t.Fatal("concurrent removal left an orphan")
		}
	}
}
