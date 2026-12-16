package controllers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

type socketFixture struct {
	controller *SessionController
	session    models.Session
	url        string
	finished   chan context.Context
	ctx        context.Context
}

func newSocketFixture(t *testing.T) *socketFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	sessions := runtime.NewSessionRegistry()
	manager := transports.NewAgentManager(sessions)
	t.Cleanup(manager.Close)
	c := NewSessionController(nil, runtime.NewHostRegistry(), sessions, manager, nil)
	s := c.sessions.Register(uuid.Nil, "host", "pi")
	f := &socketFixture{controller: c, session: s, finished: make(chan context.Context, 10), ctx: ctx}
	mux := chi.NewRouter()
	mux.Get("/sessions/{session_id}/ws", func(w http.ResponseWriter, r *http.Request) {
		c.serveAgentSocket(w, r, auth.Identity{})
		f.finished <- r.Context()
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	f.url = "ws" + strings.TrimPrefix(server.URL, "http") + "/sessions/" + s.ID + "/ws"

	return f
}

func (f *socketFixture) wait(t *testing.T) {
	t.Helper()
	for {
		lease, err := f.controller.sessions.Attach(uuid.Nil, f.session.ID)
		if err != runtime.ErrSessionAttached {
			if lease != nil {
				lease.Release()
			}

			return
		}
		if f.ctx.Err() != nil {
			t.Fatal("socket lease was not released")
		}
		goruntime.Gosched()
	}
}

func (f *socketFixture) dial(t *testing.T) *websocket.Conn {
	t.Helper()
	conn, response, err := websocket.Dial(f.ctx, f.url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		t.Fatal("upgrade did not return 101")
	}
	t.Cleanup(func() { conn.CloseNow() })
	// Wait for the successful handler to RETURN before using its socket. The
	// server cancels request.Context on return; pumps must remain usable.
	select {
	case requestContext := <-f.finished:
		select {
		case <-requestContext.Done():
		case <-f.ctx.Done():
			t.Fatal("request context was not cancelled after handler returned")
		}
	case <-f.ctx.Done():
		t.Fatal("socket handler did not return after adoption")
	}

	return conn
}

func socketExchange(t *testing.T, ctx context.Context, conn *websocket.Conn, body string) map[string]json.RawMessage {
	t.Helper()
	if err := conn.Write(ctx, websocket.MessageText, []byte(body)); err != nil {
		t.Fatal(err)
	}
	kind, data, err := conn.Read(ctx)
	if err != nil || kind != websocket.MessageText {
		t.Fatalf("read: %v, %s", err, data)
	}
	var response map[string]json.RawMessage
	if err := json.Unmarshal(data, &response); err != nil {
		t.Fatal(err)
	}

	return response
}

func TestAgentSocketMultipleUpdatesAndCompletion(t *testing.T) {
	f := newSocketFixture(t)
	conn := f.dial(t)
	for _, state := range []string{"needs_input", "working", "needs_input", "working"} {
		response := socketExchange(t, f.ctx, conn, `{"id":" label ","type":"state_update","state":"`+state+`"}`)
		var session models.SessionResponse
		if len(response) != 3 || string(response["type"]) != `"ack"` || string(response["id"]) != `"label"` || json.Unmarshal(response["session"], &session) != nil || session.State != models.AgentState(state) || session.ID != f.session.ID || session.HostID != f.session.HostID || session.UpdatedAt.Before(f.session.UpdatedAt) {
			t.Fatalf("unexpected ack: %s", response)
		}
	}
	response := socketExchange(t, f.ctx, conn, `{"id":"final","type":"completed"}`)
	var session models.SessionResponse
	if string(response["id"]) != `"final"` || json.Unmarshal(response["session"], &session) != nil || session.State != models.StateIdle {
		t.Fatalf("expected final idle ack: %s", response)
	}
	_, _, err := conn.Read(f.ctx)
	if websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("expected normal closure, got %v", err)
	}
	f.wait(t)
	// Completion ends only the connection, not registration.
	next := f.dial(t)
	next.CloseNow()
	f.wait(t)
}

func TestAgentSocketInvalidMessagesContinue(t *testing.T) {
	f := newSocketFixture(t)
	conn := f.dial(t)
	for _, body := range []string{"", "{", "null", "[]", "123", `"text"`, `{}`, `{"id":" "}`, `{"id":2,"type":"completed"}`, `{"id":"x","type":"completed","State":"working"}`, `{"id":"x","type":"completed","extra":true}`, `{"id":"x","type":"completed","state":null}`, `{"id":"x","type":"completed","state":"working"}`, `{"id":"x","type":"state_update"}`, `{"id":"x","type":"state_update","state":null}`, `{"id":"x","type":"state_update","state":1}`, `{"id":"x","type":"state_update","state":"completed"}`, `{"id":"x","type":"state_update","state":"idle"}`, `{"id":"x","type":"state_update","state":"paused"}`, `{"id":"x","type":"state_update","state":" working"}`, `{"id":"x","type":"unknown"}`, `{"id":"x","type":"completed"} {}`} {
		response := socketExchange(t, f.ctx, conn, body)
		if string(response["type"]) != `"error"` || len(response["error"]) == 0 || response["session"] != nil {
			t.Fatalf("invalid body %q: %s", body, response)
		}
		if strings.Contains(body, `"id":"x"`) && json.Valid([]byte(body)) && string(response["id"]) != `"x"` {
			t.Fatalf("lost correlation for %q", body)
		}
	}
	response := socketExchange(t, f.ctx, conn, `{"id":"ok","type":"state_update","state":"working"}`)
	if string(response["type"]) != `"ack"` {
		t.Fatal("invalid messages ended the loop")
	}
	conn.CloseNow()
	f.wait(t)
}

func TestAgentSocketConflictDisconnectAndDelete(t *testing.T) {
	f := newSocketFixture(t)
	conn := f.dial(t)
	_, response, err := websocket.Dial(f.ctx, f.url, nil)
	if err == nil || response == nil || response.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate attach: %v, %v", response, err)
	}
	<-f.finished
	ack := socketExchange(t, f.ctx, conn, `{"id":"working","type":"state_update","state":"working"}`)
	var previous models.SessionResponse
	if json.Unmarshal(ack["session"], &previous) != nil {
		t.Fatal("missing snapshot")
	}
	conn.CloseNow()
	f.wait(t)
	// A read-only reconnect and abrupt disconnect leave registration intact.
	next := f.dial(t)
	next.CloseNow()
	f.wait(t)
	next = f.dial(t)
	leaseConflict, err := f.controller.sessions.Attach(uuid.Nil, f.session.ID)
	if err != runtime.ErrSessionAttached || leaseConflict != nil {
		t.Fatal("reconnection was not attached")
	}
	if !f.controller.sessions.Unregister(uuid.Nil, f.session.ID) {
		t.Fatal("session disappeared after disconnect")
	}
	if _, _, err := next.Read(f.ctx); err == nil {
		t.Fatal("deletion did not close socket")
	}
	f.wait(t)
}

func TestAgentSocketBadUpgradeReleasesLease(t *testing.T) {
	f := newSocketFixture(t)
	response, err := http.Get("http" + strings.TrimPrefix(f.url, "ws"))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad upgrade returned %d", response.StatusCode)
	}
	<-f.finished
	_, rejected, err := websocket.Dial(f.ctx, f.url, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"https://foreign.invalid"}}})
	if err == nil || rejected == nil || rejected.StatusCode != http.StatusForbidden {
		t.Fatal("cross-origin upgrade was not rejected")
	}
	<-f.finished
	conn := f.dial(t)
	conn.CloseNow()
	f.wait(t)
}

func TestAgentSocketRejectsInvalidUTF8Completion(t *testing.T) {
	f := newSocketFixture(t)
	conn := f.dial(t)
	socketExchange(t, f.ctx, conn, `{"id":"working","type":"state_update","state":"working"}`)
	body := append([]byte(`{"id":"`), 0xff)
	body = append(body, []byte(`","type":"completed"}`)...)
	if err := conn.Write(f.ctx, websocket.MessageText, body); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.Read(f.ctx); websocket.CloseStatus(err) != websocket.StatusInvalidFramePayloadData {
		t.Fatalf("close = %v, want invalid frame payload", err)
	}
	f.wait(t)
	next := f.dial(t)
	next.CloseNow()
	f.wait(t)
}

func TestAgentSocketReadLimitAndBinary(t *testing.T) {
	for _, binary := range []bool{false, true} {
		t.Run(map[bool]string{false: "oversized", true: "binary"}[binary], func(t *testing.T) {
			f := newSocketFixture(t)
			conn := f.dial(t)
			kind, data, want := websocket.MessageText, []byte(strings.Repeat("x", 4097)), websocket.StatusMessageTooBig
			if binary {
				kind, data, want = websocket.MessageBinary, []byte("x"), websocket.StatusUnsupportedData
			}
			if err := conn.Write(f.ctx, kind, data); err != nil {
				t.Fatal(err)
			}
			if _, _, err := conn.Read(f.ctx); websocket.CloseStatus(err) != want {
				t.Fatalf("close = %v, want %d", err, want)
			}
			f.wait(t)
			next := f.dial(t)
			next.CloseNow()
			f.wait(t)
		})
	}
}
