package models

import (
	"encoding/json"
	"time"
)

// RegisterHostRequest enrolls a device by name in a trusted deployment.
type RegisterHostRequest struct {
	Name string `json:"name"`
}

type RegisterHostResponse struct {
	Credential string `json:"credential"`
}

type HostActivityRequest struct {
	Active *bool `json:"active"` // Required to distinguish omitted/null from false.
}

type HostActivityResponse struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

type RegisterClientRequest struct {
	Name         string        `json:"name"`
	Capabilities *Capabilities `json:"capabilities"`
}

type RegisterClientResponse struct {
	Credential string `json:"credential"`
}

type ClientAvailabilityRequest struct {
	Available *bool `json:"available"`
}

type ClientAvailabilityResponse struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Capabilities Capabilities `json:"capabilities"`
	Available    bool         `json:"available"`
}

type ClientCapabilitiesRequest struct {
	Capabilities *Capabilities `json:"capabilities"`
}

type ClientCapabilitiesResponse struct {
	Capabilities Capabilities `json:"capabilities"`
}

// AdminClientResponse uses persistent enrollment identity, not a public runtime ID.
type AdminClientResponse struct {
	DeviceID     string       `json:"device_id"`
	Name         string       `json:"name"`
	Capabilities Capabilities `json:"capabilities"`
	Priority     int64        `json:"priority"`
}

type AdminClientsResponse struct {
	Clients []AdminClientResponse `json:"clients"`
}

type RegisterSessionRequest struct {
	Agent string `json:"agent"`
}

type UpdateSessionStateRequest struct {
	State string `json:"state"`
}

// SessionResponse works on runtime data
type SessionResponse struct {
	ID        string     `json:"id"`
	HostID    string     `json:"host_id"`
	Agent     string     `json:"agent"`
	State     AgentState `json:"state"`
	Summary   string     `json:"summary"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// SessionsSnapshot is the complete current inventory, not a historical event log.
type SessionsSnapshot struct {
	Revision uint64                 `json:"revision"`
	Hosts    []SessionsHostResponse `json:"hosts"`
}

// SessionsHostResponse groups sessions by public runtime host identity.
type SessionsHostResponse struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Sessions []SessionResponse `json:"sessions"`
}

// AgentSocketRequest is one text message (at most 4 KiB). ID is a nonempty,
// trimmed correlation label, not necessarily a UUID. state_update accepts only
// working/needs_input; completed must omit state and ends this connection.
// request accepts prompt/actions only; response_ack accepts response_id only.
type AgentSocketRequest struct {
	ID         string   `json:"id"`
	Type       string   `json:"type"`
	State      *string  `json:"state,omitempty"`
	Prompt     string   `json:"prompt,omitempty"`
	Actions    []Action `json:"actions,omitempty"`
	ResponseID string   `json:"response_id,omitempty"`
}

// AgentSocketAck confirms the update; completed returns idle before normal close.
// This is not a human-response delivery receipt or a turn-completed event.
type AgentSocketAck struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	Session SessionResponse `json:"session"`
}

// AgentSocketError rejects a message without changing state or ending the loop.
type AgentSocketError struct {
	Type  string `json:"type"`
	ID    string `json:"id,omitempty"`
	Error string `json:"error"`
}

// ClientConnectedEvent is the initial SSE handshake, not a replayable event.
type ClientConnectedEvent struct {
	ClientID string `json:"client_id"`
}

type InteractionRequestEvent struct {
	Request Request `json:"request"`
	Notify  bool    `json:"notify"`
}

type NotificationEvent struct {
	SessionID string `json:"session_id"`
	RequestID string `json:"request_id"`
	Prompt    string `json:"prompt"`
}

// RequestCancelledEvent dismisses an explicitly withdrawn question; public IDs only.
type RequestCancelledEvent struct {
	RequestID string `json:"request_id"`
	SessionID string `json:"session_id"`
}

type SubmitResponseRequest struct {
	ActionID string          `json:"action_id"`
	Payload  json.RawMessage `json:"payload"`
}

type ResponseStatusEvent struct {
	RequestID  string         `json:"request_id"`
	ResponseID string         `json:"response_id"`
	Status     ResponseStatus `json:"status"`
}

type FailedResponseError struct {
	Error string `json:"error"`
	ResponseStatusEvent
}

type AgentRequestAck struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	RequestID string          `json:"request_id"`
	Session   SessionResponse `json:"session"`
}

type AgentActionResponse struct {
	Type     string         `json:"type"`
	Response ActionResponse `json:"response"`
}

type AgentResponseAck struct {
	Type       string         `json:"type"`
	ID         string         `json:"id"`
	ResponseID string         `json:"response_id"`
	Status     ResponseStatus `json:"status"`
}

type Choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type ChooseParams struct {
	Choices []Choice `json:"choices"`
}

type ReplyTextPayload struct {
	Text string `json:"text"`
}

type ChoosePayload struct {
	ChoiceID string `json:"choice_id"`
}

type ErrorResponse struct {
	Error string `json:"error"`
}
