package transports

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/kunrex/homelab/agents/src/models"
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
		update := "completed"
		if request.Type == "state_update" {
			update = *request.State
		}
		session, err := c.identity.UpdateAttachedSessionState(c.manager.sessions, c.id, c.lease, update)
		if err != nil {
			terminalQueued = c.send(models.AgentSocketError{Type: "error", ID: request.ID, Error: "session unavailable"}, true) == nil

			return
		}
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
	for key := range fields {
		if key != "id" && key != "type" && key != "state" {
			return request, false
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return models.AgentSocketRequest{ID: capturedID}, false
	}
	request.ID = capturedID
	if decoder.Decode(new(any)) != io.EOF || request.ID == "" {
		return request, false
	}
	switch request.Type {
	case "state_update":
		return request, request.State != nil && (*request.State == "working" || *request.State == "needs_input")
	case "completed":
		_, hasState := fields["state"]

		return request, !hasState
	default:
		return request, false
	}
}
