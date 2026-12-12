package models

import "time"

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

type ErrorResponse struct {
	Error string `json:"error"`
}
