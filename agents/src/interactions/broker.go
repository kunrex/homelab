// Package interactions coordinates concrete runtime interactions and transports.
package interactions

import (
	"sync"

	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

// Broker serializes acceptance and receipt events. Registry locks are never held
// over sends or lifecycle DB refreshes. Accepted SSE is enqueued BEFORE the WS
// response, so a fast adapter cannot cause accepted-after-delivered ordering.
type Broker struct {
	mu           sync.Mutex
	sessions     *runtime.SessionRegistry
	agents       *transports.AgentManager
	frontends    *transports.ClientManager
	destinations *runtime.ClientDestinations
}

func New(sessions *runtime.SessionRegistry, agents *transports.AgentManager, frontends *transports.ClientManager, destinations *runtime.ClientDestinations) *Broker {
	b := &Broker{sessions: sessions, agents: agents, frontends: frontends, destinations: destinations}
	agents.SetInteractionHandlers(transports.InteractionHandlers{Request: b.Request, ResponseAck: b.ResponseAck, Changed: b.FlushFailures})

	return b
}

func (b *Broker) Request(identity auth.Identity, sessionID string, lease *runtime.SessionLease, message models.AgentSocketRequest) (models.AgentRequestAck, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	request, session, err := identity.CreateRequest(b.sessions, sessionID, lease, message)
	if err != nil {
		return models.AgentRequestAck{}, err
	}
	destinations := b.destinations.Current()
	if destinations.ActionClientID != "" {
		_ = b.frontends.Send(destinations.ActionClientID, "interaction_request", models.InteractionRequestEvent{Request: request, Notify: destinations.ActionClientID == destinations.NotificationClientID})
	}
	if destinations.NotificationClientID != "" && destinations.NotificationClientID != destinations.ActionClientID {
		_ = b.frontends.Send(destinations.NotificationClientID, "notification", models.NotificationEvent{SessionID: sessionID, RequestID: request.ID, Prompt: request.Prompt})
	}

	return models.AgentRequestAck{Type: "request_ack", ID: message.ID, RequestID: request.ID, Session: models.SessionResponse{ID: session.ID, HostID: session.HostID, Agent: session.Agent, State: session.State, Summary: session.Summary, UpdatedAt: session.UpdatedAt}}, nil
}

// ValidateResponse performs a read-only preflight before allocating a client identity.
// Submit still revalidates atomically when accepting the answer.
func (b *Broker) ValidateResponse(requestID string, input models.SubmitResponseRequest) error {
	return b.sessions.ValidateResponse(requestID, input.ActionID, input.Payload)
}

// Submit is independent of selection: any DB-authenticated action-capable client
// may answer. The caller supplies its public runtime identity, never a session.
func (b *Broker) Submit(requestID, clientID string, input models.SubmitResponseRequest) (models.ResponseStatusEvent, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	response, lease, err := b.sessions.AcceptResponse(requestID, clientID, input.ActionID, input.Payload)
	if err != nil {
		return models.ResponseStatusEvent{}, err
	}
	status := models.ResponseStatusEvent{RequestID: requestID, ResponseID: response.ID, Status: models.ResponseAccepted}
	_ = b.frontends.Send(clientID, "response_status", status)
	err = b.agents.SendAttached(b.sessions.ResponseSession(response.ID), lease, models.AgentActionResponse{Type: "action_response", Response: response})
	if err != nil {
		b.sessions.FailResponse(response.ID)
		status.Status = models.ResponseFailed
		b.flushFailures()
	}

	return status, err
}

func (b *Broker) ResponseAck(identity auth.Identity, sessionID string, lease *runtime.SessionLease, message models.AgentSocketRequest) (models.AgentResponseAck, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	notice, changed, err := identity.AcknowledgeResponse(b.sessions, sessionID, lease, message.ResponseID)
	if err != nil {
		return models.AgentResponseAck{}, err
	}
	if changed {
		_ = b.frontends.Send(notice.ClientID, "response_status", notice.Event)
	}

	return models.AgentResponseAck{Type: "response_ack", ID: message.ID, ResponseID: message.ResponseID, Status: notice.Event.Status}, nil
}

func (b *Broker) FlushFailures() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.flushFailures()
}

func (b *Broker) flushFailures() {
	for _, notice := range b.sessions.TakeFailures() {
		_ = b.frontends.Send(notice.ClientID, "response_status", notice.Event)
	}
}
