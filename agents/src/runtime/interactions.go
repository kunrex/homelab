package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/models"
)

var (
	ErrInteractionNotFound = errors.New("interaction not found")
	ErrInteractionConflict = errors.New("interaction no longer pending")
	ErrInvalidInteraction  = errors.New("invalid interaction")
)

type interaction struct {
	request models.Request
	status  models.RequestStatus
}

type responseRecord struct {
	response        models.ActionResponse
	sessionID       string
	clientID        string
	lease           *SessionLease
	status          models.ResponseStatus
	failureNotified bool
}

// ResponseNotice retains only the public submitting runtime destination.
type ResponseNotice struct {
	ClientID string
	Event    models.ResponseStatusEvent
}

func strictJSON(data []byte, dst any) bool {
	if len(data) == 0 || bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(dst) != nil {
		return false
	}

	return decoder.Decode(new(any)) == io.EOF
}

// ValidateActions returns an independent, normalized copy with typed parameters.
func ValidateActions(actions []models.Action) ([]models.Action, error) {
	if len(actions) == 0 {
		return nil, ErrInvalidInteraction
	}
	result := make([]models.Action, 0, len(actions))
	ids := make(map[string]bool)
	for _, action := range actions {
		action.ID = strings.TrimSpace(action.ID)
		if action.ID == "" || ids[action.ID] {
			return nil, ErrInvalidInteraction
		}
		ids[action.ID] = true
		switch action.Kind {
		case "reply_text":
			var params struct{}
			if len(action.Params) != 0 && !strictJSON(action.Params, &params) {
				return nil, ErrInvalidInteraction
			}
			action.Params = json.RawMessage(`{}`)
		case "choose":
			var params models.ChooseParams
			if !strictJSON(action.Params, &params) || len(params.Choices) == 0 {
				return nil, ErrInvalidInteraction
			}
			choices := make(map[string]bool)
			for i := range params.Choices {
				choice := &params.Choices[i]
				choice.ID = strings.TrimSpace(choice.ID)
				choice.Label = strings.TrimSpace(choice.Label)
				if choice.ID == "" || choice.Label == "" || choices[choice.ID] {
					return nil, ErrInvalidInteraction
				}
				choices[choice.ID] = true
			}
			action.Params, _ = json.Marshal(params)
		default:
			return nil, ErrInvalidInteraction
		}
		result = append(result, action)
	}

	return result, nil
}

func validatePayload(request models.Request, actionID string, payload json.RawMessage) (json.RawMessage, error) {
	for _, action := range request.Actions {
		if action.ID != actionID {
			continue
		}
		switch action.Kind {
		case "reply_text":
			var value models.ReplyTextPayload
			if !strictJSON(payload, &value) || strings.TrimSpace(value.Text) == "" {
				return nil, ErrInvalidInteraction
			}
			data, _ := json.Marshal(value)

			return data, nil
		case "choose":
			var value models.ChoosePayload
			if !strictJSON(payload, &value) {
				return nil, ErrInvalidInteraction
			}
			var params models.ChooseParams
			_ = json.Unmarshal(action.Params, &params)
			for _, choice := range params.Choices {
				if choice.ID == value.ChoiceID {
					data, _ := json.Marshal(value)

					return data, nil
				}
			}
		}
	}

	return nil, ErrInvalidInteraction
}

func cloneRequest(request models.Request) models.Request {
	request.Actions = append([]models.Action(nil), request.Actions...)
	for i := range request.Actions {
		request.Actions[i].Params = append(json.RawMessage(nil), request.Actions[i].Params...)
	}

	return request
}

// CreateRequest validates the exact active lease and mutates state under the same lock.
// Correlation IDs are unique within a session, including across reconnections.
func (r *SessionRegistry) CreateRequest(owner uuid.UUID, sessionID string, lease *SessionLease, correlation, prompt string, actions []models.Action) (models.Request, models.Session, error) {
	actions, err := ValidateActions(actions)
	correlation, prompt = strings.TrimSpace(correlation), strings.TrimSpace(prompt)
	if err != nil || correlation == "" || prompt == "" {
		return models.Request{}, models.Session{}, ErrInvalidInteraction
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, exists := r.sessions[sessionID]
	if !exists || entry.owner != owner || lease == nil || r.attachments[sessionID] != lease || lease.Context.Err() != nil {
		return models.Request{}, models.Session{}, ErrSessionNotFound
	}
	key := correlationKey{sessionID, correlation}
	if r.correlations[key] {
		return models.Request{}, models.Session{}, ErrInteractionConflict
	}
	request := models.Request{ID: uuid.NewString(), SessionID: sessionID, Prompt: prompt, Actions: actions}
	r.correlations[key] = true
	r.requests[request.ID] = &interaction{request: cloneRequest(request), status: models.RequestPending}
	entry.session.State = models.StateNeedsInput
	entry.session.UpdatedAt = time.Now().UTC()
	r.sessions[sessionID] = entry
	r.revision++

	return request, entry.session, nil
}

// CancelRequest withdraws only an owning host's pending question, without a lease
// or session mutation. Ownership is checked before status to hide foreign records.
func (r *SessionRegistry) CancelRequest(owner uuid.UUID, requestID string) (models.Request, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	request := r.requests[requestID]
	if request == nil {
		return models.Request{}, false, ErrInteractionNotFound
	}
	entry, exists := r.sessions[request.request.SessionID]
	if !exists || entry.owner != owner {
		return models.Request{}, false, ErrInteractionNotFound
	}
	if request.status == models.RequestAnswered {
		return models.Request{}, false, ErrInteractionConflict
	}
	changed := request.status == models.RequestPending
	request.status = models.RequestCancelled

	return cloneRequest(request.request), changed, nil
}

type correlationKey struct{ sessionID, id string }

// ValidateResponse checks pending status and typed payload without changing registry state.
// Acceptance must revalidate because another answer or cancellation may race this check.
func (r *SessionRegistry) ValidateResponse(requestID, actionID string, payload json.RawMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, _, err := r.validateResponseLocked(requestID, actionID, payload)

	return err
}

func (r *SessionRegistry) validateResponseLocked(requestID, actionID string, payload json.RawMessage) (*interaction, json.RawMessage, error) {
	request := r.requests[requestID]
	if request == nil {
		return nil, nil, ErrInteractionNotFound
	}
	if request.status != models.RequestPending {
		return nil, nil, ErrInteractionConflict
	}
	data, err := validatePayload(request.request, actionID, payload)

	return request, data, err
}

// AcceptResponse resolves exactly one pending request; the originating session is never caller supplied.
func (r *SessionRegistry) AcceptResponse(requestID, clientID, actionID string, payload json.RawMessage) (models.ActionResponse, *SessionLease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	request, data, err := r.validateResponseLocked(requestID, actionID, payload)
	if err != nil {
		return models.ActionResponse{}, nil, err
	}
	lease := r.attachments[request.request.SessionID]
	response := models.ActionResponse{ID: uuid.NewString(), RequestID: requestID, ActionID: actionID, Payload: data}
	request.status = models.RequestAnswered
	r.responses[response.ID] = &responseRecord{response: response, sessionID: request.request.SessionID, clientID: clientID, lease: lease, status: models.ResponseAccepted}
	response.Payload = append(json.RawMessage(nil), data...)

	return response, lease, nil
}

func notice(record *responseRecord) ResponseNotice {
	return ResponseNotice{ClientID: record.clientID, Event: models.ResponseStatusEvent{RequestID: record.response.RequestID, ResponseID: record.response.ID, Status: record.status}}
}

// AcknowledgeResponse accepts only receipt by the exact active owning socket.
func (r *SessionRegistry) AcknowledgeResponse(owner uuid.UUID, sessionID string, lease *SessionLease, responseID string) (ResponseNotice, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, exists := r.sessions[sessionID]
	record := r.responses[responseID]
	if !exists || entry.owner != owner || lease == nil || r.attachments[sessionID] != lease || lease.Context.Err() != nil || record == nil || record.sessionID != sessionID || record.lease != lease {
		return ResponseNotice{}, false, ErrInteractionNotFound
	}
	if record.status == models.ResponseDelivered {
		return notice(record), false, nil
	}
	if record.status != models.ResponseAccepted {
		return ResponseNotice{}, false, ErrInteractionConflict
	}
	record.status = models.ResponseDelivered

	return notice(record), true, nil
}

// FailResponse is terminal: requests are not reopened and no automatic retry is attempted.
func (r *SessionRegistry) FailResponse(responseID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if record := r.responses[responseID]; record != nil && record.status == models.ResponseAccepted {
		record.status = models.ResponseFailed
	}
}

// TakeFailures drains best-effort status notifications, not an SSE replay log.
func (r *SessionRegistry) TakeFailures() []ResponseNotice {
	r.mu.Lock()
	defer r.mu.Unlock()
	var result []ResponseNotice
	for _, record := range r.responses {
		if record.status == models.ResponseFailed && !record.failureNotified {
			record.failureNotified = true
			result = append(result, notice(record))
		}
	}

	return result
}

// Called only under r.mu. A disconnect fails only responses bound to that lease;
// unanswered requests survive reconnects. Explicit completion/removal cancels them.
func (r *SessionRegistry) endInteractions(sessionID string, lease *SessionLease, ended bool) {
	if ended {
		for _, request := range r.requests {
			if request.request.SessionID == sessionID && request.status == models.RequestPending {
				request.status = models.RequestCancelled
			}
		}
	}
	for _, record := range r.responses {
		if record.sessionID == sessionID && record.status == models.ResponseAccepted && (ended || record.lease == lease) {
			record.status = models.ResponseFailed
		}
	}
}

func (r *SessionRegistry) ResponseSession(responseID string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if record := r.responses[responseID]; record != nil {
		return record.sessionID
	}

	return ""
}
