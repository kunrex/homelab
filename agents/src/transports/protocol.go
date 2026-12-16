package transports

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/runtime"
)

func (c *connection) readPump() {
	defer c.manager.workers.Done()
	// A queued terminal frame transfers cleanup to the writer, so the final
	// acknowledgement is flushed before the normal close handshake.
	terminalQueued := false
	defer func() {
		if !terminalQueued {
			c.stop()
		}
	}()
	for {
		kind, data, err := c.conn.Read(c.ctx)
		if err != nil {
			return
		}
		if kind != websocket.MessageText {
			terminalQueued = c.enqueue(frame{closeAfter: true, status: websocket.StatusUnsupportedData, reason: "text messages required"}) == nil

			return
		}
		if !utf8.Valid(data) {
			terminalQueued = c.enqueue(frame{closeAfter: true, status: websocket.StatusInvalidFramePayloadData, reason: "invalid UTF-8"}) == nil

			return
		}
		request, valid := decodeAgentSocketMessage(data)
		if !valid {
			if c.send(models.AgentSocketError{Type: "error", ID: request.ID, Error: "invalid session message"}, false) != nil {
				return
			}
			continue
		}
		if request.Type == "request" || request.Type == "response_ack" {
			handlers := c.manager.interactionHandlers()
			var response any
			var interactionErr error
			switch {
			case request.Type == "request" && handlers.Request != nil:
				response, interactionErr = handlers.Request(c.identity, c.id, c.lease, request)
			case request.Type == "response_ack" && handlers.ResponseAck != nil:
				response, interactionErr = handlers.ResponseAck(c.identity, c.id, c.lease, request)
			default:
				interactionErr = runtime.ErrInvalidInteraction
			}
			if interactionErr == nil && request.Type == "request" {
				c.manager.NotifySessionChanged()
			}
			if interactionErr != nil {
				response = models.AgentSocketError{Type: "error", ID: request.ID, Error: "interaction unavailable or invalid"}
			}
			if c.send(response, false) != nil {
				return
			}
			continue
		}
		update := "completed"
		if request.Type == "state_update" {
			update = *request.State
		}
		session, err := c.identity.UpdateAttachedSessionState(c.manager.sessions, c.id, c.lease, update)
		if err != nil {
			terminalQueued = c.send(models.AgentSocketError{Type: "error", ID: request.ID, Error: "session unavailable"}, true) == nil

			return
		}
		c.manager.NotifyInteractionChanges()
		c.manager.NotifySessionChanged()
		response := models.SessionResponse{ID: session.ID, HostID: session.HostID, Agent: session.Agent, State: session.State, Summary: session.Summary, UpdatedAt: session.UpdatedAt}
		completed := request.Type == "completed"
		if c.send(models.AgentSocketAck{Type: "ack", ID: request.ID, Session: response}, completed) != nil {
			return
		}
		if completed {
			terminalQueued = true

			return
		}
	}
}

func (c *connection) send(message any, final bool) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}

	return c.enqueue(frame{data: data, closeAfter: final, status: websocket.StatusNormalClosure})
}

// decodeAgentSocketMessage captures a valid string ID even if other fields fail.
func decodeAgentSocketMessage(data []byte) (models.AgentSocketRequest, bool) {
	var request models.AgentSocketRequest
	var fields map[string]json.RawMessage
	if json.NewDecoder(bytes.NewReader(data)).Decode(&fields) != nil || fields == nil {
		return request, false
	}
	_ = json.Unmarshal(fields["id"], &request.ID)
	request.ID = strings.TrimSpace(request.ID)
	capturedID := request.ID
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return models.AgentSocketRequest{ID: capturedID}, false
	}
	request.ID = capturedID
	if decoder.Decode(new(any)) != io.EOF || request.ID == "" {
		return request, false
	}
	allowed := map[string]bool{"id": true, "type": true}
	switch request.Type {
	case "state_update":
		allowed["state"] = true
		if request.State == nil || (*request.State != "working" && *request.State != "needs_input") {
			return request, false
		}
	case "completed":
	case "request":
		allowed["prompt"], allowed["actions"] = true, true
		request.Prompt = strings.TrimSpace(request.Prompt)
		actions, err := runtime.ValidateActions(request.Actions)
		if err != nil || request.Prompt == "" {
			return request, false
		}
		request.Actions = actions
	case "response_ack":
		allowed["response_id"] = true
		if request.ResponseID == "" {
			return request, false
		}
	default:
		return request, false
	}
	for key := range fields {
		if !allowed[key] {
			return request, false
		}
	}

	return request, true
}
