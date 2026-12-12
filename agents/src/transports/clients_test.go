package transports

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	goruntime "runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kunrex/homelab/agents/src/models"
)

func readClientEvent(t *testing.T, reader *bufio.Reader) (string, string) {
	t.Helper()
	event, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	data, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	blank, err := reader.ReadString('\n')
	if err != nil || blank != "\n" {
		t.Fatalf("invalid SSE separator %q: %v", blank, err)
	}

	return strings.TrimSuffix(strings.TrimPrefix(event, "event: "), "\n"), strings.TrimSuffix(strings.TrimPrefix(data, "data: "), "\n")
}

func TestClientStreamsFanoutAndLifetime(t *testing.T) {
	m := NewClientManager()
	defer m.Close()
	finished := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, err := m.Subscribe(r.URL.Path)
		if err != nil {
			t.Error(err)

			return
		}
		defer s.Close()
		_ = s.Serve(r.Context(), w)
		finished <- r.URL.Path
	}))
	defer server.Close()
	// Close streams before server.Close waits for its active handlers.
	defer m.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	connect := func(id string) (*http.Response, *bufio.Reader) {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+id, nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { response.Body.Close() })
		if response.StatusCode != 200 || response.Header.Get("Content-Type") != "text/event-stream" || response.Header.Get("Cache-Control") != "no-cache" || response.Header.Get("X-Accel-Buffering") != "no" || response.Header.Get("Connection") != "" {
			t.Fatalf("stream headers: %v", response.Header)
		}
		reader := bufio.NewReader(response.Body)
		event, data := readClientEvent(t, reader)
		var connected models.ClientConnectedEvent
		if event != ClientEventConnected || json.Unmarshal([]byte(data), &connected) != nil || connected.ClientID != id {
			t.Fatalf("handshake: %s %s", event, data)
		}

		return response, reader
	}
	a, ar := connect("/a")
	_, br := connect("/a")
	_, cr := connect("/c")
	select {
	case <-finished:
		t.Fatal("SSE handler returned before disconnect")
	default:
	}
	payload := map[string]string{"text": "hello\nworld\r\nevent: forged"}
	if err := m.Send("/a", "question_update-1", payload); err != nil {
		t.Fatal(err)
	}
	for _, reader := range []*bufio.Reader{ar, br} {
		event, data := readClientEvent(t, reader)
		var got map[string]string
		if event != "question_update-1" || json.Unmarshal([]byte(data), &got) != nil || got["text"] != payload["text"] {
			t.Fatalf("bad semantic event: %s %s", event, data)
		}
	}
	// Different client has no queued /a event; its next event is its own.
	if err := m.Send("/c", "isolated", nil); err != nil {
		t.Fatal(err)
	}
	if event, data := readClientEvent(t, cr); event != "isolated" || data != "null" {
		t.Fatalf("cross-client delivery: %s %s", event, data)
	}
	a.Body.Close()
	select {
	case id := <-finished:
		if id != "/a" {
			t.Fatal("wrong stream disconnected")
		}
	case <-ctx.Done():
		t.Fatal("disconnect did not stop handler")
	}
	if err := m.Send("/a", "remaining", true); err != nil {
		t.Fatal(err)
	}
	if event, _ := readClientEvent(t, br); event != "remaining" {
		t.Fatal("disconnect removed the other subscription")
	}
	m.Close()
	for range 2 {
		select {
		case <-finished:
		case <-ctx.Done():
			t.Fatal("manager shutdown did not stop streams")
		}
	}
	for _, reader := range []*bufio.Reader{br, cr} {
		if _, err := reader.ReadByte(); err != io.EOF {
			t.Fatalf("stream did not end cleanly: %v", err)
		}
	}
}

type deadlineClientWriter struct {
	*httptest.ResponseRecorder
	deadlines chan time.Time
}

func (w *deadlineClientWriter) SetWriteDeadline(deadline time.Time) error {
	w.deadlines <- deadline

	return nil
}

func TestClientClearsWriteDeadlineWhileIdle(t *testing.T) {
	m := NewClientManager()
	defer m.Close()
	s, _ := m.Subscribe("client")
	w := &deadlineClientWriter{ResponseRecorder: httptest.NewRecorder(), deadlines: make(chan time.Time, 4)}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	finished := make(chan struct{})
	go func() { _ = s.Serve(ctx, w); close(finished) }()
	for _, wantZero := range []bool{false, true} {
		select {
		case deadline := <-w.deadlines:
			if deadline.IsZero() != wantZero {
				t.Fatal("frame write deadline was not set then cleared before idle wait")
			}
		case <-ctx.Done():
			t.Fatal("Serve retained write deadline while idle")
		}
	}
	cancel()
	<-finished
}

// blockingClientWriter exposes when Serve is in network I/O. Releasing the
// write is deterministic; no network-buffer sizing or sleeps are needed.
type blockingClientWriter struct {
	header  http.Header
	started chan struct{}
	release chan struct{}
	writes  atomic.Int32
	flushes atomic.Int32
	fail    bool
}

func (w *blockingClientWriter) Header() http.Header              { return w.header }
func (w *blockingClientWriter) WriteHeader(int)                  {}
func (w *blockingClientWriter) Flush()                           { w.flushes.Add(1) }
func (w *blockingClientWriter) SetWriteDeadline(time.Time) error { return nil }
func (w *blockingClientWriter) Write(data []byte) (int, error) {
	w.writes.Add(1)
	close(w.started)
	<-w.release
	if w.fail {
		return 0, errors.New("write failed")
	}

	return len(data), nil
}

func TestClientCloseWaitsForServeAndNoWritesAfterReturn(t *testing.T) {
	for _, fail := range []bool{false, true} {
		m := NewClientManager()
		s, _ := m.Subscribe("client")
		w := &blockingClientWriter{header: make(http.Header), started: make(chan struct{}), release: make(chan struct{}), fail: fail}
		served := make(chan error, 1)
		go func() { served <- s.Serve(context.Background(), w) }()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		select {
		case <-w.started:
		case <-ctx.Done():
			t.Fatal("Serve did not start write")
		}
		closed := make(chan struct{})
		go func() { m.Close(); close(closed) }()
		for s.ctx.Err() == nil && ctx.Err() == nil {
			goruntime.Gosched()
		}
		if ctx.Err() != nil {
			t.Fatal("Close did not cancel subscription")
		}
		select {
		case <-closed:
			t.Fatal("Close returned while Serve was in Write")
		default:
		}
		close(w.release)
		select {
		case <-closed:
		case <-ctx.Done():
			t.Fatal("Close did not wait for Serve to exit")
		}
		if err := <-served; (err != nil) != fail {
			t.Fatalf("write failure result: %v", err)
		}
		if err := m.Send("client", "late", nil); err != ErrClosed {
			t.Fatalf("late send: %v", err)
		}
		m.Close()
		if w.writes.Load() != 1 || (w.flushes.Load() == 0) != fail {
			t.Fatal("unexpected writes/flushes after Serve returned")
		}
		cancel()
	}
}

func TestClientQueueEvictionAndSendErrors(t *testing.T) {
	m := NewClientManager()
	defer m.Close()
	if err := m.Send("absent", "update", nil); err != ErrNotConnected {
		t.Fatalf("missing client: %v", err)
	}
	for _, event := range []string{"", "bad\nevent", "bad\rname", "bad name", "bad:name", "é"} {
		if err := m.Send("absent", event, nil); err == nil {
			t.Fatalf("accepted event name %q", event)
		}
	}
	if err := m.Send("absent", "update", make(chan int)); err == nil {
		t.Fatal("accepted unmarshalable payload")
	}
	slow, _ := m.Subscribe("client")
	healthy, _ := m.Subscribe("client")
	other, _ := m.Subscribe("other")
	for i := range clientQueueSize {
		if err := m.Send("client", "update", i); err != nil {
			t.Fatal(err)
		}
		<-healthy.outbound
	}
	if err := m.Send("client", "overflow", true); err != ErrQueueFull {
		t.Fatalf("expected partial fanout error: %v", err)
	}
	if slow.ctx.Err() == nil || healthy.ctx.Err() != nil || other.ctx.Err() != nil {
		t.Fatal("eviction cancelled wrong subscriptions")
	}
	if got := string(<-healthy.outbound); got != "event: overflow\ndata: true\n\n" {
		t.Fatalf("healthy subscription missed partial fanout: %q", got)
	}
	slow.Close() // Stale cleanup must not remove healthy subscription.
	if err := m.Send("client", "next", json.RawMessage(`{"value":1}`)); err != nil {
		t.Fatal(err)
	}
	if got := string(<-healthy.outbound); got != "event: next\ndata: {\"value\":1}\n\n" {
		t.Fatalf("raw JSON wire encoding: %q", got)
	}
	healthy.Close()
	if err := m.Send("client", "next", nil); err != ErrNotConnected {
		t.Fatalf("disconnected client: %v", err)
	}
	// A reserved subscription without Serve must not block Close.
	m.Close()
	if _, err := m.Subscribe("new"); err != ErrClosed {
		t.Fatalf("subscribe after Close: %v", err)
	}
	if err := m.Send("other", "next", nil); err != ErrClosed {
		t.Fatalf("send after Close: %v", err)
	}
	if other.ctx.Err() == nil {
		t.Fatal("shutdown did not cancel pending subscription")
	}
}
