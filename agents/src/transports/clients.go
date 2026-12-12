package transports

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/kunrex/homelab/agents/src/models"
)

const clientQueueSize = 16

const ClientEventConnected = "connected"

// ClientManager broadcasts semantic JSON events to independent SSE subscriptions.
// It does not own availability, authentication, replay, or notification selection.
type ClientManager struct {
	mu      sync.Mutex
	clients map[string]map[*ClientSubscription]struct{}
	closed  bool
	streams sync.WaitGroup
}

func NewClientManager() *ClientManager {
	return &ClientManager{clients: make(map[string]map[*ClientSubscription]struct{})}
}

// ClientSubscription belongs to exactly one client. Close removes only this
// subscription; channels are never closed, so concurrent sends cannot panic.
type ClientSubscription struct {
	manager  *ClientManager
	clientID string
	ctx      context.Context
	cancel   context.CancelFunc
	outbound chan []byte
	serving  bool
}

// Subscribe reserves a subscription before the controller starts an HTTP stream.
// Callers must Close it even if they never call Serve.
func (m *ClientManager) Subscribe(clientID string) (*ClientSubscription, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrClosed
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &ClientSubscription{manager: m, clientID: clientID, ctx: ctx, cancel: cancel, outbound: make(chan []byte, clientQueueSize)}
	if m.clients[clientID] == nil {
		m.clients[clientID] = make(map[*ClientSubscription]struct{})
	}
	m.clients[clientID][s] = struct{}{}

	return s, nil
}

func (s *ClientSubscription) Close() {
	s.manager.mu.Lock()
	defer s.manager.mu.Unlock()
	s.removeLocked()
}

func (s *ClientSubscription) removeLocked() {
	s.cancel()
	subscriptions := s.manager.clients[s.clientID]
	delete(subscriptions, s)
	if len(subscriptions) == 0 {
		delete(s.manager.clients, s.clientID)
	}
}

// Send marshals once and enqueues to ALL subscriptions, never doing network I/O
// under the lock. Success means enqueued, not delivered. A full queue evicts only
// that subscriber and returns ErrQueueFull even if healthy subscribers received
// the event (partial fanout). Event names accept only ASCII letters/digits/_/-.
func (m *ClientManager) Send(clientID string, event string, payload any) error {
	if event == "" {
		return errors.New("invalid client event name")
	}
	for _, c := range event {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return errors.New("invalid client event name")
		}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	frame := []byte(fmt.Sprintf("event: %s\ndata: %s\n\n", event, data))
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrClosed
	}
	if len(m.clients[clientID]) == 0 {
		return ErrNotConnected
	}
	var result error
	for s := range m.clients[clientID] {
		select {
		case s.outbound <- frame:
		default:
			s.removeLocked()
			result = ErrQueueFull
		}
	}

	return result
}

// Serve blocks for the HTTP stream lifetime; unlike WebSocket adoption the
// handler MUST NOT return or use a detached goroutine. No writes occur after
// Serve returns. The controller checks streaming support before subscribing.
// Errors here end the stream; callers must not append an HTTP JSON error.
func (s *ClientSubscription) Serve(ctx context.Context, w http.ResponseWriter) error {
	m := s.manager
	m.mu.Lock()
	if m.closed || s.ctx.Err() != nil || s.serving {
		m.mu.Unlock()

		return ErrNotConnected
	}
	s.serving = true
	m.streams.Add(1)
	m.mu.Unlock()
	defer m.streams.Done()
	defer s.Close()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	write := func(frame []byte) error {
		// Standard net/http supports deadlines. Custom wrappers must expose
		// Unwrap or SetWriteDeadline to retain bounded shutdown on blocked I/O.
		if err := rc.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		// Clear after every frame, not only on disconnect: an idle HTTP/2
		// stream must not be reset when this frame's deadline expires.
		defer rc.SetWriteDeadline(time.Time{})
		if _, err := w.Write(frame); err != nil {
			return err
		}

		return rc.Flush()
	}
	connected, _ := json.Marshal(models.ClientConnectedEvent{ClientID: s.clientID})
	if err := write([]byte(fmt.Sprintf("event: %s\ndata: %s\n\n", ClientEventConnected, connected))); err != nil {
		return err
	}
	for {
		if ctx.Err() != nil || s.ctx.Err() != nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-s.ctx.Done():
			return nil
		case frame := <-s.outbound:
			if err := write(frame); err != nil {
				return err
			}
		}
	}
}

// Close cancels all subscriptions and waits for active Serve loops, including
// their bounded writes. Pending subscriptions need not start Serve to shut down.
// It is safe to call repeatedly or concurrently.
func (m *ClientManager) Close() {
	m.mu.Lock()
	m.closed = true
	for _, subscriptions := range m.clients {
		for s := range subscriptions {
			s.removeLocked()
		}
	}
	m.mu.Unlock()
	m.streams.Wait()
}
