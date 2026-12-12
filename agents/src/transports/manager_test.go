package transports

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/runtime"
)

func TestSendQueueErrorsAndFinalOrdering(t *testing.T) {
	m := NewAgentManager(runtime.NewSessionRegistry())
	t.Cleanup(m.Close)
	if err := m.Send("absent", map[string]string{"type": "future"}); err != ErrNotConnected {
		t.Fatalf("missing connection: %v", err)
	}
	if err := m.Send("absent", make(chan int)); err == nil {
		t.Fatal("unsupported JSON value accepted")
	}
	c := &connection{ctx: m.ctx, outbound: make(chan frame, queueSize)}
	m.connections["session"] = c
	// No writer is running: filling the queue is deterministic, not dependent
	// on network buffering or sleeps.
	for i := range queueSize {
		if err := m.Send("session", i); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Send("session", "overflow"); err != ErrQueueFull {
		t.Fatalf("full queue: %v", err)
	}
	for i := range queueSize {
		var got int
		if err := json.Unmarshal((<-c.outbound).data, &got); err != nil || got != i {
			t.Fatalf("queue order: got %d, want %d (%v)", got, i, err)
		}
	}
	if err := c.send(map[string]string{"type": "ack"}, true); err != nil {
		t.Fatal(err)
	}
	if err := m.Send("session", "too late"); err != ErrNotConnected {
		t.Fatalf("send after final frame: %v", err)
	}
	if f := <-c.outbound; !f.closeAfter || f.status != websocket.StatusNormalClosure {
		t.Fatal("final frame did not carry normal closure")
	}
	delete(m.connections, "session") // Synthetic queue has no pumps or lease.
	m.Close()
	if err := m.Send("session", "closed"); err != ErrClosed {
		t.Fatalf("closed manager: %v", err)
	}
}

func managerSocket(t *testing.T, closed bool) (*AgentManager, *runtime.SessionRegistry, string, *websocket.Conn, context.Context) {
	t.Helper()
	sessions := runtime.NewSessionRegistry()
	session := sessions.Register(uuid.Nil, "host", "pi")
	m := NewAgentManager(sessions)
	t.Cleanup(m.Close)
	if closed {
		m.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	adopted := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lease, err := sessions.Attach(uuid.Nil, session.ID)
		if err != nil {
			adopted <- err

			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			lease.Release()
			adopted <- err

			return
		}
		adopted <- m.Adopt(conn, session.ID, auth.Identity{}, lease)
	}))
	t.Cleanup(server.Close)
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	select {
	case err := <-adopted:
		if (closed && !errors.Is(err, ErrClosed)) || (!closed && err != nil) {
			t.Fatalf("adopt: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("adoption blocked")
	}

	return m, sessions, session.ID, conn, ctx
}

func TestManagerSendBeforeFinalAckAndClose(t *testing.T) {
	m, sessions, id, conn, ctx := managerSocket(t, false)
	// Deliver an unsolicited frame while the read pump is idle.
	if err := m.Send(id, map[string]string{"type": "independent"}); err != nil {
		t.Fatal(err)
	}
	if _, data, err := conn.Read(ctx); err != nil || string(data) != `{"type":"independent"}` {
		t.Fatalf("independent outbound: %s, %v", data, err)
	}
	if err := m.Send(id, map[string]string{"type": "future_reply", "id": "outbound"}); err != nil {
		t.Fatal(err)
	}
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"id":"final","type":"completed"}`)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"future_reply", "ack"} {
		kind, data, err := conn.Read(ctx)
		var got struct {
			Type string `json:"type"`
		}
		if err != nil || kind != websocket.MessageText || json.Unmarshal(data, &got) != nil || got.Type != want {
			t.Fatalf("want %s: %s, %v", want, data, err)
		}
	}
	if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("final close: %v", err)
	}
	m.Close() // Waits for cleanup, including reservation release.
	lease, err := sessions.Attach(uuid.Nil, id)
	if err != nil {
		t.Fatalf("completed socket retained lease: %v", err)
	}
	lease.Release()
}

func TestManagerCloseStopsPumpsAndReleasesLease(t *testing.T) {
	m, sessions, id, conn, ctx := managerSocket(t, false)
	m.Close() // Reader is blocked waiting for input; Close must unblock it.
	if _, _, err := conn.Read(ctx); err == nil {
		t.Fatal("manager close left socket open")
	}
	m.mu.Lock()
	remaining := len(m.connections)
	m.mu.Unlock()
	if remaining != 0 {
		t.Fatal("manager retained stopped connection")
	}
	lease, err := sessions.Attach(uuid.Nil, id)
	if err != nil {
		t.Fatal(err)
	}
	lease.Release()
	m.Close() // Idempotent.
}

func TestAdoptClosedManagerOwnsFailureCleanup(t *testing.T) {
	_, sessions, id, conn, ctx := managerSocket(t, true)
	if _, _, err := conn.Read(ctx); err == nil {
		t.Fatal("rejected adoption left socket open")
	}
	lease, err := sessions.Attach(uuid.Nil, id)
	if err != nil {
		t.Fatalf("rejected adoption retained lease: %v", err)
	}
	lease.Release()
}
