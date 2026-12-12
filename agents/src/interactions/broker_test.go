package interactions

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

type sseEvent struct {
	name string
	data json.RawMessage
}

func stream(t *testing.T, clients *transports.ClientManager, id string) <-chan sseEvent {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sub, err := clients.Subscribe(id)
		if err != nil {
			return
		}
		defer sub.Close()
		_ = sub.Serve(r.Context(), w)
	}))
	t.Cleanup(server.Close)
	response, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { response.Body.Close() })
	events := make(chan sseEvent, 32)
	go func() {
		defer close(events)
		scanner := bufio.NewScanner(response.Body)
		var event sseEvent
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				event.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				event.data = json.RawMessage(strings.TrimPrefix(line, "data: "))
			case line == "":
				events <- event
				event = sseEvent{}
			}
		}
	}()
	nextEvent(t, events, "connected", nil)
	return events
}

func nextEvent(t *testing.T, events <-chan sseEvent, name string, value any) {
	t.Helper()
	select {
	case event, ok := <-events:
		if !ok || event.name != name {
			t.Fatalf("event: %+v, want %s", event, name)
		}
		if value != nil && json.Unmarshal(event.data, value) != nil {
			t.Fatalf("invalid data: %s", event.data)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("waiting for %s", name)
	}
}

func agentSocket(t *testing.T, sessions *runtime.SessionRegistry, agents *transports.AgentManager, sessionID string) (*websocket.Conn, context.Context) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lease, err := sessions.Attach(uuid.Nil, sessionID)
		if err != nil {
			http.Error(w, "attached", 409)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			lease.Release()
			return
		}
		_ = agents.Adopt(conn, sessionID, auth.Identity{}, lease)
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return conn, ctx
}

func send(t *testing.T, ctx context.Context, conn *websocket.Conn, data string) {
	t.Helper()
	if err := conn.Write(ctx, websocket.MessageText, []byte(data)); err != nil {
		t.Fatal(err)
	}
}

func receive(t *testing.T, ctx context.Context, conn *websocket.Conn, value any) {
	t.Helper()
	_, data, err := conn.Read(ctx)
	if err != nil || json.Unmarshal(data, value) != nil {
		t.Fatalf("WS read %s: %v", data, err)
	}
}

func TestValidateResponsePreflight(t *testing.T) {
	sessions := runtime.NewSessionRegistry()
	agents := transports.NewAgentManager(sessions)
	clients := transports.NewClientManager()
	t.Cleanup(agents.Close)
	t.Cleanup(clients.Close)
	broker := New(sessions, agents, clients, &runtime.ClientDestinations{})
	session := sessions.Register(uuid.Nil, "host", "pi")
	lease, _ := sessions.Attach(uuid.Nil, session.ID)
	defer lease.Release()
	request, _, err := sessions.CreateRequest(uuid.Nil, session.ID, lease, "question", "?", []models.Action{{ID: "reply", Kind: "reply_text"}})
	if err != nil {
		t.Fatal(err)
	}
	valid := models.SubmitResponseRequest{ActionID: "reply", Payload: json.RawMessage(`{"text":"ok"}`)}
	if err := broker.ValidateResponse(uuid.NewString(), valid); !errors.Is(err, runtime.ErrInteractionNotFound) {
		t.Fatalf("missing request: %v", err)
	}
	for _, input := range []models.SubmitResponseRequest{{}, {ActionID: "missing", Payload: valid.Payload}, {ActionID: "reply", Payload: json.RawMessage(`null`)}} {
		if err := broker.ValidateResponse(request.ID, input); !errors.Is(err, runtime.ErrInvalidInteraction) {
			t.Fatalf("invalid response: %v", err)
		}
	}
	// Repeated valid preflights leave the request pending for actual acceptance.
	for range 2 {
		if err := broker.ValidateResponse(request.ID, valid); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := sessions.AcceptResponse(request.ID, "client", valid.ActionID, valid.Payload); err != nil {
		t.Fatal(err)
	}
	if err := broker.ValidateResponse(request.ID, valid); !errors.Is(err, runtime.ErrInteractionConflict) {
		t.Fatalf("answered request: %v", err)
	}
	if _, err := broker.Submit(request.ID, "loser", valid); !errors.Is(err, runtime.ErrInteractionConflict) {
		t.Fatalf("submit after competing acceptance: %v", err)
	}
}

func TestRuntimeInteractionFlow(t *testing.T) {
	sessions := runtime.NewSessionRegistry()
	agents := transports.NewAgentManager(sessions)
	clients := transports.NewClientManager()
	t.Cleanup(clients.Close)
	t.Cleanup(agents.Close)
	destinations := &runtime.ClientDestinations{}
	broker := New(sessions, agents, clients, destinations)
	action := stream(t, clients, "action")
	notification := stream(t, clients, "notification")
	other := stream(t, clients, "other")
	session := sessions.Register(uuid.Nil, "host", "pi")
	conn, ctx := agentSocket(t, sessions, agents, session.ID)
	destinations.Replace(runtime.DestinationSnapshot{ActionClientID: "action", NotificationClientID: "action"})
	send(t, ctx, conn, `{"id":"one","type":"request","prompt":"Which?","actions":[{"id":"reply","kind":"reply_text"}]}`)
	var ack models.AgentRequestAck
	receive(t, ctx, conn, &ack)
	if ack.Type != "request_ack" || ack.Session.ID != session.ID || ack.Session.State != models.StateNeedsInput {
		t.Fatalf("ack %+v", ack)
	}
	var question models.InteractionRequestEvent
	nextEvent(t, action, "interaction_request", &question)
	if !question.Notify || question.Request.ID != ack.RequestID {
		t.Fatalf("question %+v", question)
	}
	// Duplicate correlation IDs do not redispatch; state-only updates remain compatible.
	send(t, ctx, conn, `{"id":"one","type":"request","prompt":"Which?","actions":[{"id":"reply","kind":"reply_text"}]}`)
	var rejected models.AgentSocketError
	receive(t, ctx, conn, &rejected)
	if rejected.Type != "error" {
		t.Fatal("duplicate not rejected")
	}
	if _, err := broker.Submit(ack.RequestID, "action", models.SubmitResponseRequest{ActionID: "reply", Payload: json.RawMessage(`{"text":" "}`)}); !errors.Is(err, runtime.ErrInvalidInteraction) {
		t.Fatalf("invalid payload %v", err)
	}
	accepted, err := broker.Submit(ack.RequestID, "other", models.SubmitResponseRequest{ActionID: "reply", Payload: json.RawMessage(`{"text":"yes"}`)})
	if err != nil {
		t.Fatal(err)
	}
	var status models.ResponseStatusEvent
	nextEvent(t, other, "response_status", &status)
	if status != accepted || status.Status != models.ResponseAccepted {
		t.Fatalf("accepted %+v", status)
	}
	var response models.AgentActionResponse
	receive(t, ctx, conn, &response)
	if response.Type != "action_response" || response.Response.RequestID != ack.RequestID || response.Response.ID != accepted.ResponseID {
		t.Fatalf("response %+v", response)
	}
	// Receipt goes to the exact submitting frontend, not the newly selected one.
	destinations.Replace(runtime.DestinationSnapshot{ActionClientID: "action", NotificationClientID: "notification"})
	send(t, ctx, conn, `{"id":"receipt","type":"response_ack","response_id":"`+accepted.ResponseID+`"}`)
	var receipt models.AgentResponseAck
	receive(t, ctx, conn, &receipt)
	nextEvent(t, other, "response_status", &status)
	if receipt.Status != models.ResponseDelivered || status.Status != models.ResponseDelivered {
		t.Fatal("missing receipt")
	}
	send(t, ctx, conn, `{"id":"again","type":"response_ack","response_id":"`+accepted.ResponseID+`"}`)
	receive(t, ctx, conn, &receipt)
	// Successive question with distinct action and notification destinations.
	send(t, ctx, conn, `{"id":"two","type":"request","prompt":"Next?","actions":[{"id":"pick","kind":"choose","params":{"choices":[{"id":"a","label":"A"}]}}]}`)
	receive(t, ctx, conn, &ack)
	nextEvent(t, action, "interaction_request", &question)
	if question.Notify || question.Request.ID != ack.RequestID {
		t.Fatalf("split question %+v", question)
	}
	var notice models.NotificationEvent
	nextEvent(t, notification, "notification", &notice)
	if notice.RequestID != ack.RequestID {
		t.Fatal("wrong notification")
	}
	// Concurrent frontend answers resolve only once, even from non-selected clients.
	var wg sync.WaitGroup
	results := make(chan models.ResponseStatusEvent, 2)
	for range 2 {
		wg.Go(func() {
			status, err := broker.Submit(ack.RequestID, "other", models.SubmitResponseRequest{ActionID: "pick", Payload: json.RawMessage(`{"choice_id":"a"}`)})
			if err == nil {
				results <- status
			} else if !errors.Is(err, runtime.ErrInteractionConflict) {
				t.Errorf("submit %v", err)
			}
		})
	}
	wg.Wait()
	close(results)
	if len(results) != 1 {
		t.Fatalf("resolved %d times", len(results))
	}
	second := <-results
	nextEvent(t, other, "response_status", &status)
	if status != second {
		t.Fatalf("duplicate receipt SSE or wrong acceptance: %+v", status)
	}
	receive(t, ctx, conn, &response)
	// Completion fails unacknowledged answers and cancels pending questions.
	send(t, ctx, conn, `{"id":"three","type":"request","prompt":"Pending?","actions":[{"id":"reply","kind":"reply_text"}]}`)
	receive(t, ctx, conn, &ack)
	nextEvent(t, action, "interaction_request", nil)
	nextEvent(t, notification, "notification", nil)
	send(t, ctx, conn, `{"id":"done","type":"completed"}`)
	var done models.AgentSocketAck
	receive(t, ctx, conn, &done)
	if done.Session.State != models.StateIdle {
		t.Fatal("completion not idle")
	}
	nextEvent(t, other, "response_status", &status)
	if status.ResponseID != second.ResponseID || status.Status != models.ResponseFailed {
		t.Fatalf("failed %+v", status)
	}
	if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("close %v", err)
	}
	if _, err := broker.Submit(ack.RequestID, "other", models.SubmitResponseRequest{ActionID: "reply", Payload: json.RawMessage(`{"text":"late"}`)}); !errors.Is(err, runtime.ErrInteractionConflict) {
		t.Fatalf("late answer %v", err)
	}
}

func TestDisconnectedResponseFailsWithoutFalseDelivery(t *testing.T) {
	sessions := runtime.NewSessionRegistry()
	agents := transports.NewAgentManager(sessions)
	clients := transports.NewClientManager()
	t.Cleanup(clients.Close)
	t.Cleanup(agents.Close)
	broker := New(sessions, agents, clients, &runtime.ClientDestinations{})
	events := stream(t, clients, "submitter")
	session := sessions.Register(uuid.Nil, "host", "pi")
	conn, ctx := agentSocket(t, sessions, agents, session.ID)
	send(t, ctx, conn, `{"id":"one","type":"request","prompt":"?","actions":[{"id":"reply","kind":"reply_text"}]}`)
	var ack models.AgentRequestAck
	receive(t, ctx, conn, &ack)
	// No destinations is still a successful pending request, not claimed delivery.
	accepted, err := broker.Submit(ack.RequestID, "submitter", models.SubmitResponseRequest{ActionID: "reply", Payload: json.RawMessage(`{"text":"yes"}`)})
	if err != nil {
		t.Fatal(err)
	}
	nextEvent(t, events, "response_status", nil)
	var response models.AgentActionResponse
	receive(t, ctx, conn, &response)
	conn.CloseNow()
	var status models.ResponseStatusEvent
	nextEvent(t, events, "response_status", &status)
	if status.Status != models.ResponseFailed || status.ResponseID != accepted.ResponseID {
		t.Fatalf("disconnect %+v", status)
	}
	// Pending requests survive disconnect, but submitting without a socket is a
	// terminal failed answer (503 at HTTP), not a false success or automatic retry.
	lease, err := sessions.Attach(uuid.Nil, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	request, _, err := sessions.CreateRequest(uuid.Nil, session.ID, lease, "offline", "?", []models.Action{{ID: "reply", Kind: "reply_text"}})
	if err != nil {
		t.Fatal(err)
	}
	lease.Release()
	failed, err := broker.Submit(request.ID, "submitter", models.SubmitResponseRequest{ActionID: "reply", Payload: json.RawMessage(`{"text":"yes"}`)})
	if err == nil || failed.Status != models.ResponseFailed {
		t.Fatalf("offline %+v %v", failed, err)
	}
	nextEvent(t, events, "response_status", &status)
	if status.Status != models.ResponseAccepted {
		t.Fatal("missing initial acceptance")
	}
	nextEvent(t, events, "response_status", &status)
	if status.Status != models.ResponseFailed {
		t.Fatal("missing failure")
	}
}
