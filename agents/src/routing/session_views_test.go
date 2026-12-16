package routing

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/interactions"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

func TestSessionViewsSortedPublicInventory(t *testing.T) {
	sessions, hosts := runtime.NewSessionRegistry(), runtime.NewHostRegistry()
	views := NewSessionViews(sessions, hosts, nil, nil)
	data, _ := json.Marshal(views.Snapshot())
	if string(data) != `{"revision":0,"hosts":[]}` {
		t.Fatalf("empty inventory: %s", data)
	}
	for _, name := range []string{"zeta", "alpha", "alpha"} {
		owner := uuid.New()
		host := hosts.EnsureHost(owner, name)
		for range 2 {
			sessions.Register(owner, host.ID, "pi")
		}
	}
	got := views.Snapshot()
	if got.Revision != 6 || len(got.Hosts) != 3 || got.Hosts[0].Name != "alpha" || got.Hosts[2].Name != "zeta" || got.Hosts[0].ID >= got.Hosts[1].ID {
		t.Fatalf("wrong host grouping/order: %+v", got)
	}
	for _, host := range got.Hosts {
		if len(host.Sessions) != 2 || host.Sessions[0].ID >= host.Sessions[1].ID || host.Sessions[0].HostID != host.ID {
			t.Fatalf("wrong session grouping/order: %+v", host)
		}
	}
	if !reflect.DeepEqual(got, views.Snapshot()) {
		t.Fatal("snapshot order unstable")
	}
}

func TestSessionViewsLiveSSEAndSocketMutations(t *testing.T) {
	sessions, hosts := runtime.NewSessionRegistry(), runtime.NewHostRegistry()
	frontends := transports.NewClientManager()
	defer frontends.Close()
	destinations := &runtime.ClientDestinations{}
	destinations.Select([]runtime.DestinationCandidate{
		{ClientID: "history-unavailable", Connected: true, Capabilities: models.CanShowHistory},
		{ClientID: "history-other", Connected: true, Available: true, Capabilities: models.CanShowHistory},
		{ClientID: "notify-action", Connected: true, Available: true, Capabilities: models.CanNotify | models.CanGiveAction},
	})
	views := NewSessionViews(sessions, hosts, destinations, frontends)
	agents := transports.NewAgentManager(sessions)
	defer agents.Close()
	interactions.New(sessions, agents, frontends, destinations)
	agents.SetSessionChangeHandler(views.Publish)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/events/") {
			sub, err := frontends.Subscribe(strings.TrimPrefix(r.URL.Path, "/events/"))
			if err != nil {
				t.Error(err)

				return
			}
			defer sub.Close()
			views.Publish()
			_ = sub.Serve(r.Context(), w)

			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/ws/")
		lease, err := sessions.Attach(uuid.Nil, id)
		if err != nil {
			t.Error(err)

			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			lease.Release()

			return
		}
		_ = agents.Adopt(conn, id, auth.Identity{}, lease)
	}))
	defer server.Close()
	connect := func(id string) *bufio.Reader {
		t.Helper()
		r, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/events/"+id, nil)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		reader := bufio.NewReader(res.Body)
		line, _ := reader.ReadString('\n')
		if line != "event: connected\n" {
			t.Fatalf("first event = %q", line)
		}
		_, _ = reader.ReadString('\n')
		_, _ = reader.ReadString('\n')

		return reader
	}
	one := connect("history-unavailable")
	two := connect("history-other")
	nonObserver := connect("notify-action")
	readSnapshot := func(reader *bufio.Reader, revision uint64, state models.AgentState) {
		t.Helper()
		for {
			event, err := reader.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			data, _ := reader.ReadString('\n')
			_, _ = reader.ReadString('\n')
			if event != "event: sessions_snapshot\n" {
				t.Fatalf("unexpected event %q", event)
			}
			var snapshot models.SessionsSnapshot
			if err := json.Unmarshal([]byte(strings.TrimPrefix(data, "data: ")), &snapshot); err != nil {
				t.Fatal(err)
			}
			if snapshot.Revision < revision {
				continue // Repeated initial full snapshots are harmless.
			}
			if snapshot.Revision != revision {
				t.Fatalf("revision %d, want %d", snapshot.Revision, revision)
			}
			if state == "" {
				if snapshot.Hosts == nil || len(snapshot.Hosts) != 0 {
					t.Fatalf("expected empty hosts: %+v", snapshot)
				}
			} else if len(snapshot.Hosts) != 1 || snapshot.Hosts[0].Name != "workstation" || len(snapshot.Hosts[0].Sessions) != 1 || snapshot.Hosts[0].Sessions[0].State != state {
				t.Fatalf("wrong live inventory: %+v", snapshot)
			}

			return
		}
	}
	check := func(revision uint64, state models.AgentState) {
		readSnapshot(one, revision, state)
		readSnapshot(two, revision, state)
	}
	check(0, "")
	host := hosts.EnsureHost(uuid.Nil, "workstation")
	session := sessions.Register(uuid.Nil, host.ID, "pi")
	views.Publish()
	check(1, models.StateIdle)
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/ws/"+session.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	for i, frame := range []string{
		`{"id":"work","type":"state_update","state":"working"}`,
		`{"id":"work-again","type":"state_update","state":"working"}`,
		`{"id":"q","type":"request","prompt":"?","actions":[{"id":"reply","kind":"reply_text"}]}`,
		`{"id":"done","type":"completed"}`,
	} {
		if err := conn.Write(ctx, websocket.MessageText, []byte(frame)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := conn.Read(ctx); err != nil {
			t.Fatal(err)
		}
		check(uint64(i+2), []models.AgentState{models.StateWorking, models.StateWorking, models.StateNeedsInput, models.StateIdle}[i])
	}
	if !sessions.Unregister(uuid.Nil, session.ID) {
		t.Fatal("unregister failed")
	}
	views.Publish()
	check(6, "")
	// A marker proves no inventory was queued for the notify/action-only stream.
	if err := frontends.Send("notify-action", "marker", struct{}{}); err != nil {
		t.Fatal(err)
	}
	for {
		line, err := nonObserver.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "event: sessions_snapshot\n" {
			t.Fatal("non-history client received inventory")
		}
		if line == "event: marker\n" {
			break
		}
	}
	cancel() // Stop SSE handlers before httptest.Server.Close waits for them.
}
