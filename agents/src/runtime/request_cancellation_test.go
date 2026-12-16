package runtime

import (
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/models"
)

func TestCancelRequestOwnershipLifecycleAndIsolation(t *testing.T) {
	r := NewSessionRegistry()
	owner := uuid.New()
	session := r.Register(owner, "host", "pi")
	lease, _ := r.Attach(owner, session.ID)
	request, _, _ := r.CreateRequest(owner, session.ID, lease, "one", "?", textActions())
	other, _, _ := r.CreateRequest(owner, session.ID, lease, "two", "?", textActions())
	lease.Release() // REST cancellation must work with no socket or active lease.
	revision, before := r.Snapshot()
	for _, id := range []string{request.ID, uuid.NewString()} {
		if _, changed, err := r.CancelRequest(uuid.New(), id); !errors.Is(err, ErrInteractionNotFound) || changed {
			t.Fatalf("foreign/unknown: %v %v", changed, err)
		}
	}
	for i := range 2 {
		copy, changed, err := r.CancelRequest(owner, request.ID)
		if err != nil || changed != (i == 0) || !reflect.DeepEqual(copy, request) {
			t.Fatalf("cancel: %+v %v %v", copy, changed, err)
		}
		copy.Actions[0].Params[0] = '!'
		copy.Actions[0].ID = "changed"
	}
	afterRevision, after := r.Snapshot()
	if revision != afterRevision || !reflect.DeepEqual(before, after) || r.requests[other.ID].status != models.RequestPending || len(r.responses) != 0 || len(r.correlations) != 2 {
		t.Fatal("cancel changed session inventory, another request, responses or correlations")
	}
	if err := r.ValidateResponse(request.ID, "reply", json.RawMessage(`{"text":"late"}`)); !errors.Is(err, ErrInteractionConflict) {
		t.Fatalf("late answer: %v", err)
	}
	r.Unregister(owner, session.ID)
	if _, _, err := r.CancelRequest(owner, request.ID); !errors.Is(err, ErrInteractionNotFound) {
		t.Fatalf("removed session: %v", err)
	}
}

func TestCancelAnsweredRequestPreservesReceipt(t *testing.T) {
	r := NewSessionRegistry()
	owner := uuid.New()
	session := r.Register(owner, "host", "pi")
	lease, _ := r.Attach(owner, session.ID)
	defer lease.Release()
	request, _, _ := r.CreateRequest(owner, session.ID, lease, "one", "?", textActions())
	response, _, _ := r.AcceptResponse(request.ID, "client", "reply", json.RawMessage(`{"text":"yes"}`))
	if _, _, err := r.CancelRequest(uuid.New(), request.ID); !errors.Is(err, ErrInteractionNotFound) {
		t.Fatalf("foreign answered: %v", err)
	}
	if _, changed, err := r.CancelRequest(owner, request.ID); changed || !errors.Is(err, ErrInteractionConflict) {
		t.Fatalf("answered: %v %v", changed, err)
	}
	if _, changed, err := r.AcknowledgeResponse(owner, session.ID, lease, response.ID); err != nil || !changed {
		t.Fatalf("receipt: %v %v", changed, err)
	}
}

func TestCancelAndAnswerResolveAtomically(t *testing.T) {
	for range 100 {
		r := NewSessionRegistry()
		owner := uuid.New()
		session := r.Register(owner, "host", "pi")
		lease, _ := r.Attach(owner, session.ID)
		request, _, _ := r.CreateRequest(owner, session.ID, lease, "one", "?", textActions())
		var cancelErr, answerErr error
		var changed bool
		var wg sync.WaitGroup
		wg.Go(func() { _, changed, cancelErr = r.CancelRequest(owner, request.ID) })
		wg.Go(func() {
			_, _, answerErr = r.AcceptResponse(request.ID, "client", "reply", json.RawMessage(`{"text":"yes"}`))
		})
		wg.Wait()
		if cancelErr == nil {
			if !changed || !errors.Is(answerErr, ErrInteractionConflict) || len(r.responses) != 0 || r.requests[request.ID].status != models.RequestCancelled {
				t.Fatal("cancellation winner left a response")
			}
		} else if !errors.Is(cancelErr, ErrInteractionConflict) || answerErr != nil || changed || len(r.responses) != 1 || r.requests[request.ID].status != models.RequestAnswered {
			t.Fatalf("answer winner: %v %v", cancelErr, answerErr)
		}
		lease.Release()
	}
}
