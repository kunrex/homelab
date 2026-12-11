package models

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

type ErrorResponse struct {
	Error string `json:"error"`
}
