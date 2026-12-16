// Package transports owns concrete agent WebSocket and frontend SSE transports.
package transports

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/runtime"
)

var (
	ErrClosed           = errors.New("socket manager closed")
	ErrNotConnected     = errors.New("session not connected")
	ErrQueueFull        = errors.New("socket outbound queue full")
	ErrAlreadyConnected = errors.New("session already connected")
)

const queueSize = 16

type frame struct {
	data       []byte
	closeAfter bool
	status     websocket.StatusCode
	reason     string
}

// AgentManager owns all adopted connections and their two pumps. NewAgentManager starts
// no goroutines; Close stops connections and waits for both pumps to exit.
type AgentManager struct {
	mu             sync.Mutex
	connections    map[string]*connection
	sessions       *runtime.SessionRegistry
	ctx            context.Context
	cancel         context.CancelFunc
	closed         bool
	workers        sync.WaitGroup
	handlers       InteractionHandlers
	sessionChanged func()
}

// NewAgentManager binds live connections to the shared runtime session registry.
func NewAgentManager(sessions *runtime.SessionRegistry) *AgentManager {
	ctx, cancel := context.WithCancel(context.Background())

	return &AgentManager{connections: make(map[string]*connection), sessions: sessions, ctx: ctx, cancel: cancel}
}

// InteractionHandlers are installed once during setup; transports do not import the coordinator.
type InteractionHandlers struct {
	Request     func(auth.Identity, string, *runtime.SessionLease, models.AgentSocketRequest) (models.AgentRequestAck, error)
	ResponseAck func(auth.Identity, string, *runtime.SessionLease, models.AgentSocketRequest) (models.AgentResponseAck, error)
	Changed     func()
}

func (m *AgentManager) SetInteractionHandlers(handlers InteractionHandlers) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.handlers = handlers
}

func (m *AgentManager) interactionHandlers() InteractionHandlers {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.handlers
}

// NotifyInteractionChanges runs after registry mutations and outside transport locks.
func (m *AgentManager) NotifyInteractionChanges() {
	if handler := m.interactionHandlers().Changed; handler != nil {
		handler()
	}
}

// SetSessionChangeHandler installs the inventory hook once during setup.
func (m *AgentManager) SetSessionChangeHandler(handler func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessionChanged = handler
}

// NotifySessionChanged runs only after successful session mutations, outside all locks.
func (m *AgentManager) NotifySessionChanged() {
	m.mu.Lock()
	handler := m.sessionChanged
	m.mu.Unlock()
	if handler != nil {
		handler()
	}
}

// SendAttached prevents a replacement connection from receiving an old lease's response.
func (m *AgentManager) SendAttached(sessionID string, lease *runtime.SessionLease, message models.AgentActionResponse) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	m.mu.Lock()
	c, closed := m.connections[sessionID], m.closed
	m.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if c == nil || lease == nil || c.lease != lease {
		return ErrNotConnected
	}

	return c.enqueue(frame{data: data})
}

type connection struct {
	manager   *AgentManager
	id        string
	identity  auth.Identity
	lease     *runtime.SessionLease
	conn      *websocket.Conn
	ctx       context.Context
	cancel    context.CancelFunc
	stopLease func() bool
	once      sync.Once
	mu        sync.Mutex
	closing   bool
	outbound  chan frame
}

// Adopt takes ownership of conn and lease on ALL outcomes, including rejection.
// Its context is independent of the upgrade request; callers may return at once.
func (m *AgentManager) Adopt(conn *websocket.Conn, id string, identity auth.Identity, lease *runtime.SessionLease) error {
	m.mu.Lock()
	var err error
	if m.closed {
		err = ErrClosed
	} else if m.connections[id] != nil {
		err = ErrAlreadyConnected
	}
	if err != nil {
		m.mu.Unlock()
		conn.CloseNow()
		lease.Release()

		return err
	}
	ctx, cancel := context.WithCancel(m.ctx)
	c := &connection{manager: m, id: id, identity: identity, lease: lease, conn: conn, ctx: ctx, cancel: cancel, outbound: make(chan frame, queueSize)}
	c.stopLease = context.AfterFunc(lease.Context, cancel)
	conn.SetReadLimit(4096)
	m.connections[id] = c
	// Serialize Add against Close's transition to closed and subsequent Wait.
	m.workers.Add(2)
	m.mu.Unlock()
	go c.readPump()
	go c.writePump()

	return nil
}

// Send marshals immediately and enqueues a text frame in the same ordered queue
// as protocol acknowledgements. Success means enqueued, NOT delivered. A closing
// connection rejects sends; full queues never block the caller.
func (m *AgentManager) Send(sessionID string, message any) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	m.mu.Lock()
	c, closed := m.connections[sessionID], m.closed
	m.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if c == nil {
		return ErrNotConnected
	}

	return c.enqueue(frame{data: data})
}

func (c *connection) enqueue(f frame) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing || c.ctx.Err() != nil {
		return ErrNotConnected
	}
	select {
	case c.outbound <- f:
		if f.closeAfter {
			c.closing = true
		}

		return nil
	default:
		return ErrQueueFull
	}
}

func (c *connection) stop() {
	c.once.Do(func() {
		c.cancel()
		c.stopLease()
		c.conn.CloseNow()
		c.manager.mu.Lock()
		if c.manager.connections[c.id] == c {
			delete(c.manager.connections, c.id)
		}
		c.manager.mu.Unlock()
		// Remove the map entry BEFORE releasing the authoritative reservation.
		c.lease.Release()
	})
	c.manager.NotifyInteractionChanges()
}

func (c *connection) writePump() {
	defer c.manager.workers.Done()
	defer c.stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case f := <-c.outbound:
			if f.data != nil {
				ctx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
				err := c.conn.Write(ctx, websocket.MessageText, f.data)
				cancel()
				if err != nil {
					return
				}
			}
			if f.closeAfter {
				_ = c.conn.Close(f.status, f.reason)

				return
			}
		}
	}
}

// Close rejects new adoptions/sends, stops connections, and waits for all pumps.
// It may be called more than once or concurrently.
func (m *AgentManager) Close() {
	m.mu.Lock()
	m.closed = true
	m.cancel()
	connections := make([]*connection, 0, len(m.connections))
	for _, c := range m.connections {
		connections = append(connections, c)
	}
	m.mu.Unlock()
	for _, c := range connections {
		c.stop()
	}
	m.workers.Wait()
}
