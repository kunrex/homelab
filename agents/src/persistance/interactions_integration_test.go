package persistance_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

func TestInteractionsIntegration(t *testing.T) {
	pool := integrationPool(t)
	store := persistance.NewDeviceStore(pool)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	enroll := func(kind models.DeviceKind, capabilities models.Capabilities) string {
		t.Helper()
		credential := uuid.NewString()
		if err := store.Enroll(ctx, "interaction device", kind, capabilities, auth.HashCredential(credential)); err != nil {
			t.Fatal(err)
		}
		return credential
	}
	host := enroll(models.DeviceHost, 0)
	foreignHost := enroll(models.DeviceHost, 0)
	action := enroll(models.DeviceClient, models.CanGiveAction|models.CanNotify)
	submitter := enroll(models.DeviceClient, models.CanGiveAction)
	untouched := enroll(models.DeviceClient, models.CanGiveAction)
	history := enroll(models.DeviceClient, models.CanShowHistory)
	sessions, hosts, clients := runtime.NewSessionRegistry(), runtime.NewHostRegistry(), runtime.NewClientRegistry()
	agents, frontends := transports.NewAgentManager(sessions), transports.NewClientManager()
	defer agents.Close()
	defer frontends.Close()
	identity, err := auth.AuthenticateHost(ctx, store, "Bearer "+host)
	if err != nil {
		t.Fatal(err)
	}
	session := identity.RegisterSession(hosts, sessions, "pi")
	client, err := auth.AuthenticateClient(ctx, store, "Bearer "+action)
	if err != nil {
		t.Fatal(err)
	}
	client.ReportAvailability(clients, true)
	server := httptest.NewServer(newIntegrationRouter(store, hosts, clients, sessions, agents, frontends, ""))
	defer server.Close()
	call := func(method, path, credential, body string, want int) []byte {
		t.Helper()
		request, _ := http.NewRequestWithContext(ctx, method, server.URL+path, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+credential)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, _ := io.ReadAll(response.Body)
		if response.StatusCode != want {
			t.Fatalf("%s: %d want %d: %s", path, response.StatusCode, want, data)
		}
		return data
	}
	stream := func(credential string) *bufio.Reader {
		t.Helper()
		request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/clients/events", nil)
		request.Header.Set("Authorization", "Bearer "+credential)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != 200 {
			t.Fatalf("SSE: %d", response.StatusCode)
		}
		t.Cleanup(func() { response.Body.Close() })
		return bufio.NewReader(response.Body)
	}
	event := func(reader *bufio.Reader, want string, value any) {
		t.Helper()
		name, err := reader.ReadString('\n')
		if err != nil || name != "event: "+want+"\n" {
			t.Fatalf("SSE %q %v", name, err)
		}
		data, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if value != nil && json.Unmarshal([]byte(strings.TrimPrefix(data, "data: ")), value) != nil {
			t.Fatalf("data %s", data)
		}
		if blank, _ := reader.ReadString('\n'); blank != "\n" {
			t.Fatal("invalid SSE frame")
		}
	}
	actionEvents := stream(action)
	// Close streams before server.Close (which waits for handlers).
	defer cancel()
	event(actionEvents, "connected", nil)
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/sessions/"+session.ID+"/ws", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + host}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	exchange := func(message string, value any) {
		t.Helper()
		if err := conn.Write(ctx, websocket.MessageText, []byte(message)); err != nil {
			t.Fatal(err)
		}
		_, data, err := conn.Read(ctx)
		if err != nil || json.Unmarshal(data, value) != nil {
			t.Fatalf("socket %s %v", data, err)
		}
	}
	var ack models.AgentRequestAck
	exchange(`{"id":"q1","type":"request","prompt":"Which?","actions":[{"id":"reply","kind":"reply_text"}]}`, &ack)
	var question models.InteractionRequestEvent
	event(actionEvents, "interaction_request", &question)
	if !question.Notify || question.Request.ID != ack.RequestID {
		t.Fatal("incorrect routing")
	}
	path := "/requests/" + ack.RequestID + "/responses"
	for _, credential := range []string{"invalid", host, uuid.NewString()} {
		call("POST", "/requests/invalid/responses", credential, "not json", 401)
	}
	call("POST", "/requests/invalid/responses", history, "not json", 403)
	rejectWithoutAllocation := func(path, credential, body string, want int) {
		t.Helper()
		before := clients.Snapshot()
		call("POST", path, credential, body, want)
		if !reflect.DeepEqual(before, clients.Snapshot()) {
			t.Fatal("rejected response changed runtime client identities")
		}
	}
	rejectWithoutAllocation("/requests/invalid/responses", submitter, `{}`, 400)
	rejectWithoutAllocation("/requests/"+uuid.NewString()+"/responses", submitter, `{"action_id":"reply","payload":{"text":"ok"}}`, 404)
	for _, body := range []string{`{}`, `null`, `{"action_id":"reply"}`, `{"action_id":"reply","payload":null}`, `{"action_id":"reply","payload":{}}`, `{"action_id":"missing","payload":{"text":"ok"}}`, `{"action_id":"reply","payload":{"text":" "}}`, `{"action_id":"reply","payload":{"text":"ok","extra":true}}`, `{"action_id":"reply","payload":{"text":"ok"},"session_id":"forged"}`, `{"action_id":"reply","payload":{"text":"` + strings.Repeat("x", 4096) + `"}}`} {
		rejectWithoutAllocation(path, submitter, body, 400)
	}
	beforeAcceptance := clients.Snapshot()
	data := call("POST", path, submitter, `{"action_id":"reply","payload":{"text":"yes"}}`, 202)
	var accepted models.ResponseStatusEvent
	if json.Unmarshal(data, &accepted) != nil || accepted.Status != models.ResponseAccepted {
		t.Fatalf("accepted %s", data)
	}
	if len(clients.Snapshot()) != len(beforeAcceptance)+1 {
		t.Fatal("valid response did not allocate runtime client identity")
	}
	submitterEvents := stream(submitter)
	event(submitterEvents, "connected", nil)
	var response models.AgentActionResponse
	_, data, err = conn.Read(ctx)
	if err != nil || json.Unmarshal(data, &response) != nil || response.Response.ID != accepted.ResponseID {
		t.Fatalf("answer %s %v", data, err)
	}
	var receipt models.AgentResponseAck
	exchange(`{"id":"receipt","type":"response_ack","response_id":"`+accepted.ResponseID+`"}`, &receipt)
	var delivered models.ResponseStatusEvent
	event(submitterEvents, "response_status", &delivered)
	if delivered.Status != models.ResponseDelivered || receipt.Status != models.ResponseDelivered {
		t.Fatal("delivery not confirmed")
	}
	rejectWithoutAllocation(path, untouched, `{"action_id":"reply","payload":{"text":"again"}}`, 409)
	call("DELETE", "/requests/"+ack.RequestID, foreignHost, "", 404)
	call("DELETE", "/requests/"+ack.RequestID, host, "", 409)
	for _, credential := range []string{"invalid", action, history, uuid.NewString()} {
		call("DELETE", "/requests/invalid", credential, "", 401)
	}
	call("DELETE", "/requests/invalid", host, "", 400)
	call("DELETE", "/requests/"+uuid.NewString(), host, "", 404)
	exchange(`{"id":"cancel-local","type":"request","prompt":"Answered locally?","actions":[{"id":"reply","kind":"reply_text"}]}`, &ack)
	event(actionEvents, "interaction_request", nil)
	cancelPath := "/requests/" + ack.RequestID
	call("DELETE", cancelPath, foreignHost, "", 404)
	beforeRevision, beforeSessions := sessions.Snapshot()
	if data := call("DELETE", cancelPath, host, "ignored body", 204); len(data) != 0 {
		t.Fatal("cancellation returned a body")
	}
	var cancelled models.RequestCancelledEvent
	event(actionEvents, "request_cancelled", &cancelled)
	if cancelled.RequestID != ack.RequestID || cancelled.SessionID != session.ID {
		t.Fatalf("cancellation event: %+v", cancelled)
	}
	call("DELETE", cancelPath, host, "", 204)
	call("DELETE", cancelPath, foreignHost, "", 404)
	afterRevision, afterSessions := sessions.Snapshot()
	if beforeRevision != afterRevision || !reflect.DeepEqual(beforeSessions, afterSessions) {
		t.Fatal("cancellation mutated session inventory")
	}
	rejectWithoutAllocation(cancelPath+"/responses", untouched, `{"action_id":"reply","payload":{"text":"late"}}`, 409)
	exchange(`{"id":"q2","type":"request","prompt":"Next?","actions":[{"id":"reply","kind":"reply_text"}]}`, &ack)
	event(actionEvents, "interaction_request", nil)
	call("DELETE", "/sessions/"+session.ID, host, "", 204)
	rejectWithoutAllocation("/requests/"+ack.RequestID+"/responses", untouched, `{"action_id":"reply","payload":{"text":"late"}}`, 409)
	call("DELETE", cancelPath, host, "", 404)
	pool.Close()
	call("DELETE", "/requests/invalid", host, "", 503)
	call("POST", "/requests/invalid/responses", submitter, "not json", 503)
}
