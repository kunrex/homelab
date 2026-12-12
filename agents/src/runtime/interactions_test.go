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

func textActions() []models.Action {
	return []models.Action{{ID: "reply", Kind: "reply_text"}}
}

func TestInteractionLeaseCorrelationAndCopies(t *testing.T) {
	r := NewSessionRegistry()
	owner := uuid.New()
	session := r.Register(owner, "host", "pi")
	lease, _ := r.Attach(owner, session.ID)
	actions := []models.Action{{ID: " pick ", Kind: "choose", Params: json.RawMessage(`{"choices":[{"id":" a ","label":" A "}]}`)}}
	request, updated, err := r.CreateRequest(owner, session.ID, lease, " corr ", " Which? ", actions)
	if err != nil || updated.State != models.StateNeedsInput || request.Prompt != "Which?" || request.Actions[0].ID != "pick" {
		t.Fatalf("create: %+v %v", request, err)
	}
	actions[0].Params[0] = '!'
	request.Actions[0].Params[0] = '!'
	if _, _, err := r.CreateRequest(owner, session.ID, lease, "corr", "Which?", textActions()); !errors.Is(err, ErrInteractionConflict) {
		t.Fatalf("duplicate: %v", err)
	}
	if _, _, err := r.CreateRequest(uuid.New(), session.ID, lease, "foreign", "?", textActions()); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("foreign: %v", err)
	}
	if _, _, err := r.AcceptResponse(request.ID, "client", "pick", json.RawMessage(`{"choice_id":"absent"}`)); !errors.Is(err, ErrInvalidInteraction) {
		t.Fatalf("choice: %v", err)
	}
	response, _, err := r.AcceptResponse(request.ID, "client", "pick", json.RawMessage(`{"choice_id":"a"}`))
	if err != nil {
		t.Fatal(err)
	}
	response.Payload[0] = '!'
	if r.responses[response.ID].response.Payload[0] != '{' {
		t.Fatal("response payload aliases storage")
	}
	if _, _, err := r.AcknowledgeResponse(uuid.New(), session.ID, lease, response.ID); err == nil {
		t.Fatal("foreign ack")
	}
	if _, _, err := r.AcknowledgeResponse(owner, session.ID, lease, uuid.NewString()); err == nil {
		t.Fatal("unknown ack")
	}
	other := r.Register(owner, "host", "pi")
	otherLease, _ := r.Attach(owner, other.ID)
	if _, _, err := r.AcknowledgeResponse(owner, other.ID, otherLease, response.ID); err == nil {
		t.Fatal("cross-session ack")
	}
	notice, changed, err := r.AcknowledgeResponse(owner, session.ID, lease, response.ID)
	if err != nil || !changed || notice.ClientID != "client" || notice.Event.Status != models.ResponseDelivered {
		t.Fatalf("receipt: %+v %v", notice, err)
	}
	if _, changed, err := r.AcknowledgeResponse(owner, session.ID, lease, response.ID); err != nil || changed {
		t.Fatalf("duplicate receipt: %v %v", changed, err)
	}
	lease.Release()
	replacement, _ := r.Attach(owner, session.ID)
	if _, _, err := r.CreateRequest(owner, session.ID, lease, "stale", "?", textActions()); err == nil {
		t.Fatal("retired request")
	}
	if _, _, err := r.AcknowledgeResponse(owner, session.ID, lease, response.ID); err == nil {
		t.Fatal("retired receipt")
	}
	next, _, err := r.CreateRequest(owner, session.ID, replacement, "next", "Next?", textActions())
	if err != nil {
		t.Fatal(err)
	}
	newResponse, _, err := r.AcceptResponse(next.ID, "new-client", "reply", json.RawMessage(`{"text":"next"}`))
	if err != nil {
		t.Fatal(err)
	}
	// Delayed repeated cleanup of the old connection cannot fail a new lease's answer.
	lease.Release()
	if _, changed, err := r.AcknowledgeResponse(owner, session.ID, replacement, newResponse.ID); err != nil || !changed {
		t.Fatalf("old cleanup affected replacement response: %v", err)
	}
}

func TestInteractionConcurrentResolutionAndLifecycle(t *testing.T) {
	for _, ending := range []string{"disconnect", "completed", "delete"} {
		t.Run(ending, func(t *testing.T) {
			r := NewSessionRegistry()
			owner := uuid.New()
			session := r.Register(owner, "host", "pi")
			lease, _ := r.Attach(owner, session.ID)
			first, _, _ := r.CreateRequest(owner, session.ID, lease, "one", "?", textActions())
			pending, _, _ := r.CreateRequest(owner, session.ID, lease, "two", "?", textActions())
			// Both contenders can pass preflight, but acceptance still resolves only once.
			for range 2 {
				if err := r.ValidateResponse(first.ID, "reply", json.RawMessage(`{"text":"hello"}`)); err != nil {
					t.Fatal(err)
				}
			}
			var wg sync.WaitGroup
			results := make(chan models.ActionResponse, 2)
			for range 2 {
				wg.Go(func() {
					response, _, err := r.AcceptResponse(first.ID, "client", "reply", json.RawMessage(`{"text":"hello"}`))
					if err == nil {
						results <- response
					} else if !errors.Is(err, ErrInteractionConflict) {
						t.Errorf("accept: %v", err)
					}
				})
			}
			wg.Wait()
			close(results)
			if len(results) != 1 {
				t.Fatalf("accepted %d responses", len(results))
			}
			response := <-results
			switch ending {
			case "disconnect":
				lease.Release()
			case "completed":
				_, _ = r.UpdateAttachedState(owner, session.ID, lease, "completed")
			case "delete":
				r.Unregister(owner, session.ID)
			}
			failures := r.TakeFailures()
			if len(failures) != 1 || failures[0].Event.ResponseID != response.ID || failures[0].Event.Status != models.ResponseFailed {
				t.Fatalf("failures: %+v", failures)
			}
			if len(r.TakeFailures()) != 0 {
				t.Fatal("duplicate failure")
			}
			if _, _, err := r.AcknowledgeResponse(owner, session.ID, lease, response.ID); err == nil {
				t.Fatal("failed delivered")
			}
			_, _, err := r.AcceptResponse(pending.ID, "client", "reply", json.RawMessage(`{"text":"next"}`))
			if ending == "disconnect" && err != nil {
				t.Fatal("disconnect cancelled pending request")
			}
			if ending != "disconnect" && !errors.Is(err, ErrInteractionConflict) {
				t.Fatalf("late response: %v", err)
			}
		})
	}
}

func TestValidateResponseIsReadOnly(t *testing.T) {
	r := NewSessionRegistry()
	owner := uuid.New()
	session := r.Register(owner, "host", "pi")
	lease, _ := r.Attach(owner, session.ID)
	defer lease.Release()
	request, updated, err := r.CreateRequest(owner, session.ID, lease, "question", "?", append(textActions(), models.Action{ID: "pick", Kind: "choose", Params: json.RawMessage(`{"choices":[{"id":"a","label":"A"}]}`)}))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, requestID, actionID, payload string
		want                               error
	}{
		{"missing request", uuid.NewString(), "reply", `{"text":"ok"}`, ErrInteractionNotFound},
		{"missing action", request.ID, "", `{"text":"ok"}`, ErrInvalidInteraction},
		{"unknown action", request.ID, "missing", `{"text":"ok"}`, ErrInvalidInteraction},
		{"missing payload", request.ID, "reply", ``, ErrInvalidInteraction},
		{"null payload", request.ID, "reply", `null`, ErrInvalidInteraction},
		{"empty payload", request.ID, "reply", `{}`, ErrInvalidInteraction},
		{"blank text", request.ID, "reply", `{"text":" "}`, ErrInvalidInteraction},
		{"extra field", request.ID, "reply", `{"text":"ok","extra":true}`, ErrInvalidInteraction},
		{"invalid choice", request.ID, "pick", `{"choice_id":"missing"}`, ErrInvalidInteraction},
		{"valid choice", request.ID, "pick", `{"choice_id":"a"}`, nil},
		{"valid text", request.ID, "reply", `{"text":"ok"}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := r.ValidateResponse(tc.requestID, tc.actionID, json.RawMessage(tc.payload)); !errors.Is(err, tc.want) {
				t.Fatalf("validation: %v, want %v", err, tc.want)
			}
			if len(r.responses) != 0 || len(r.requests) != 1 || len(r.correlations) != 1 || r.requests[request.ID].status != models.RequestPending || !reflect.DeepEqual(r.requests[request.ID].request, request) || r.sessions[session.ID].session != updated || r.attachments[session.ID] != lease {
				t.Fatal("preflight changed registry state")
			}
		})
	}
	response, _, err := r.AcceptResponse(request.ID, "client", "reply", json.RawMessage(`{"text":"ok"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.ValidateResponse(request.ID, "reply", json.RawMessage(`{"text":"ok"}`)); !errors.Is(err, ErrInteractionConflict) || r.responses[response.ID].status != models.ResponseAccepted {
		t.Fatalf("answered preflight: %v", err)
	}
	pending, _, _ := r.CreateRequest(owner, session.ID, lease, "cancelled", "?", textActions())
	_, _ = r.UpdateState(owner, session.ID, "completed")
	if err := r.ValidateResponse(pending.ID, "reply", json.RawMessage(`{"text":"ok"}`)); !errors.Is(err, ErrInteractionConflict) || r.requests[pending.ID].status != models.RequestCancelled {
		t.Fatalf("cancelled preflight: %v", err)
	}
}

func TestActionValidation(t *testing.T) {
	for _, data := range []string{
		`[]`, `[{"id":"","kind":"reply_text"}]`, `[{"id":"a","kind":"arbitrary"}]`,
		`[{"id":"a","kind":"reply_text","params":{"x":1}}]`, `[{"id":"a","kind":"reply_text","params":null}]`,
		`[{"id":"a","kind":"reply_text"},{"id":" a ","kind":"reply_text"}]`,
		`[{"id":"a","kind":"choose","params":{}}]`,
		`[{"id":"a","kind":"choose","params":{"choices":[{"id":"a","label":" "}]}}]`,
		`[{"id":"a","kind":"choose","params":{"choices":[{"id":"a","label":"A"},{"id":" a ","label":"B"}]}}]`,
		`[{"id":"a","kind":"choose","params":{"choices":[{"id":"a","label":"A","extra":true}]}}]`,
	} {
		var actions []models.Action
		if json.Unmarshal([]byte(data), &actions) != nil {
			t.Fatal("bad fixture")
		}
		if _, err := ValidateActions(actions); err == nil {
			t.Errorf("accepted %s", data)
		}
	}
	request := models.Request{Actions: textActions()}
	for _, payload := range []string{`null`, `{}`, `{"text":" "}`, `{"text":1}`, `{"text":"ok","extra":1}`, `{"text":"ok"} {}`} {
		if _, err := validatePayload(request, "reply", json.RawMessage(payload)); err == nil {
			t.Errorf("accepted %s", payload)
		}
	}
	if _, err := validatePayload(request, "missing", json.RawMessage(`{"text":"ok"}`)); err == nil {
		t.Fatal("unknown action")
	}
	request.Actions = []models.Action{{ID: "pick", Kind: "choose", Params: json.RawMessage(`{"choices":[{"id":"a","label":"A"}]}`)}}
	for _, payload := range []string{`null`, `{}`, `{"choice_id":"missing"}`, `{"choice_id":"a","extra":1}`, `{"choice_id":1}`} {
		if _, err := validatePayload(request, "pick", json.RawMessage(payload)); err == nil {
			t.Errorf("accepted choice payload %s", payload)
		}
	}
}
