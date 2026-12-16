package interactions

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

func TestCancelDismissesOriginalAndCurrentRecipients(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(map[bool]string{false: "split", true: "shared"}[shared], func(t *testing.T) {
			sessions := runtime.NewSessionRegistry()
			agents := transports.NewAgentManager(sessions)
			clients := transports.NewClientManager()
			t.Cleanup(agents.Close)
			t.Cleanup(clients.Close)
			destinations := &runtime.ClientDestinations{}
			broker := New(sessions, agents, clients, destinations)
			original := stream(t, clients, "original")
			notification := stream(t, clients, "notification")
			current := stream(t, clients, "current")
			unrelated := stream(t, clients, "unrelated")
			notificationID := "notification"
			if shared {
				notificationID = "original"
			}
			destinations.Replace(runtime.DestinationSnapshot{ActionClientID: "original", NotificationClientID: notificationID})
			session := sessions.Register(uuid.Nil, "host", "pi")
			lease, _ := sessions.Attach(uuid.Nil, session.ID)
			ack, err := broker.Request(auth.Identity{}, session.ID, lease, models.AgentSocketRequest{ID: "one", Prompt: "?", Actions: []models.Action{{ID: "reply", Kind: "reply_text"}}})
			if err != nil {
				t.Fatal(err)
			}
			nextEvent(t, original, "interaction_request", nil)
			if !shared {
				nextEvent(t, notification, "notification", nil)
			}
			if len(broker.recipients[ack.RequestID]) != map[bool]int{false: 2, true: 1}[shared] {
				t.Fatal("wrong original recipients")
			}
			lease.Release()
			destinations.Replace(runtime.DestinationSnapshot{ActionClientID: "current", NotificationClientID: "current"})
			if err := broker.Cancel(auth.Identity{}, ack.RequestID); err != nil {
				t.Fatal(err)
			}
			for _, events := range []<-chan sseEvent{original, current} {
				var event models.RequestCancelledEvent
				nextEvent(t, events, "request_cancelled", &event)
				if event.RequestID != ack.RequestID || event.SessionID != session.ID {
					t.Fatalf("cancelled %+v", event)
				}
			}
			if !shared {
				nextEvent(t, notification, "request_cancelled", nil)
			}
			if err := broker.Cancel(auth.Identity{}, ack.RequestID); err != nil {
				t.Fatal(err)
			}
			// Ordered marker frames prove no duplicate or unrelated cancellation was queued.
			for id, events := range map[string]<-chan sseEvent{"original": original, "notification": notification, "current": current, "unrelated": unrelated} {
				_ = clients.Send(id, "marker", struct{}{})
				nextEvent(t, events, "marker", nil)
			}
			if _, err := broker.Submit(ack.RequestID, "current", models.SubmitResponseRequest{ActionID: "reply", Payload: json.RawMessage(`{"text":"late"}`)}); !errors.Is(err, runtime.ErrInteractionConflict) {
				t.Fatalf("late answer: %v", err)
			}
		})
	}
}

func TestCancelWithoutConnectedRecipients(t *testing.T) {
	sessions := runtime.NewSessionRegistry()
	agents := transports.NewAgentManager(sessions)
	clients := transports.NewClientManager()
	defer agents.Close()
	defer clients.Close()
	destinations := &runtime.ClientDestinations{}
	broker := New(sessions, agents, clients, destinations)
	session := sessions.Register(uuid.Nil, "host", "pi")
	lease, _ := sessions.Attach(uuid.Nil, session.ID)
	for _, id := range []string{"", "offline"} {
		destinations.Replace(runtime.DestinationSnapshot{ActionClientID: id})
		ack, err := broker.Request(auth.Identity{}, session.ID, lease, models.AgentSocketRequest{ID: "question" + id, Prompt: "?", Actions: []models.Action{{ID: "reply", Kind: "reply_text"}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := broker.Cancel(auth.Identity{}, ack.RequestID); err != nil {
			t.Fatalf("best effort: %v", err)
		}
	}
	lease.Release()
}
