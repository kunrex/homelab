package models

import (
	"encoding/json"
	"time"
)

type DeviceKind string

const (
	DeviceHost   DeviceKind = "host"
	DeviceClient DeviceKind = "client"
)

// Host is a runtime identity, discarded when the hub restarts.
type Host struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

type AgentState string

const (
	StateWorking     AgentState = "working"
	StateIdle        AgentState = "idle"
	StatePaused      AgentState = "paused"
	StateNeedsAction AgentState = "needs_action"
)

type Session struct {
	ID        string     `json:"id"`
	HostID    string     `json:"host_id"`
	Agent     string     `json:"agent"`
	State     AgentState `json:"state"`
	Summary   string     `json:"summary"`
	UpdatedAt time.Time  `json:"updated_at"`
}

type Action struct {
	ID     string          `json:"id"`
	Kind   string          `json:"kind"`
	Params json.RawMessage `json:"params,omitempty"`
}

type Request struct {
	ID        string   `json:"id"`
	SessionID string   `json:"session_id"`
	Prompt    string   `json:"prompt"`
	Actions   []Action `json:"actions"`
}

// RequestStatus is the hub-owned request lifecycle displayed by the frontend.
type RequestStatus string

const (
	RequestPending   RequestStatus = "pending"
	RequestAnswered  RequestStatus = "answered"
	RequestCancelled RequestStatus = "cancelled"
)

type AgentEvent struct {
	ID        string    `json:"id"`
	SessionID string    `json:"session_id"`
	Kind      string    `json:"kind"`
	Summary   string    `json:"summary"`
	Request   *Request  `json:"request,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type ActionResponse struct {
	ID        string          `json:"id"`
	RequestID string          `json:"request_id"`
	ActionID  string          `json:"action_id"`
	Payload   json.RawMessage `json:"payload"`
}

// ResponseStatus reports hub-to-agent answer delivery progress back to the submitting frontend.
type ResponseStatus string

const (
	ResponseAccepted  ResponseStatus = "accepted"
	ResponseDelivered ResponseStatus = "delivered" // Adapter receipt, not confirmed runtime application.
	ResponseFailed    ResponseStatus = "failed"
)

type Capabilities uint32

const (
	CanNotify Capabilities = 1 << iota
	CanShowHistory
	CanGiveAction
)

// Valid rejects undefined flags; zero explicitly removes all capabilities.
func (c Capabilities) Valid() bool {
	return c & ^(CanNotify|CanShowHistory|CanGiveAction) == 0
}

func (c Capabilities) Has(flag Capabilities) bool {
	return c&flag == flag
}

type Client struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Capabilities Capabilities `json:"capabilities"`
}

// ClientAvailability is an explicit runtime report, not a session view or expiring presence.
type ClientAvailability struct {
	Client
	Available bool
}

type Presence struct {
	ClientID         string    `json:"client_id"`
	Available        bool      `json:"available"`
	ViewingSessionID string    `json:"viewing_session_id,omitempty"`
	ExpiresAt        time.Time `json:"expires_at"`
}

// Delivery carries a notification from the hub to a frontend, not an answer to an agent.
type Delivery struct {
	ID       string     `json:"id"`
	ClientID string     `json:"client_id"`
	Event    AgentEvent `json:"event"`
	OpenURL  string     `json:"open_url"`
}

// Receipt reports notification delivery status from a frontend to the hub.
type Receipt struct {
	DeliveryID string `json:"delivery_id"`
	Status     string `json:"status"` // delivered, seen, failed
}
