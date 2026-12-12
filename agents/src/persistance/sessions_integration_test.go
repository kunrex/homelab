package persistance_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/routes"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

func TestSessionEndpointsIntegration(t *testing.T) {
	pool := integrationPool(t)
	store := persistance.NewDeviceStore(pool)
	hosts := runtime.NewHostRegistry()
	sessions := runtime.NewSessionRegistry()
	manager := transports.NewAgentManager(sessions)
	t.Cleanup(manager.Close)
	handler := routes.New(store, hosts, runtime.NewClientRegistry(), sessions, manager, nil, "")
	request := func(method, path, body, credential string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if credential != "" {
			r.Header.Set("Authorization", "Bearer "+credential)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d %s, want %d", method, path, w.Code, w.Body.String(), status)
		}
		if status == http.StatusNoContent {
			if w.Body.Len() != 0 {
				t.Fatal("204 must have no body")
			}
		} else if w.Header().Get("Content-Type") != "application/json" {
			t.Fatal("response must be JSON")
		}

		return w
	}
	enroll := func(path, body string) string {
		t.Helper()
		w := request(http.MethodPost, path, body, "", http.StatusCreated)
		var response models.RegisterHostResponse
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Credential == "" {
			t.Fatal("missing enrollment credential")
		}

		return response.Credential
	}
	first := enroll("/hosts/register", `{"name":"same host"}`)
	second := enroll("/hosts/register", `{"name":"same host"}`)
	client := enroll("/clients/register", `{"name":"frontend","capabilities":0}`)
	register := func(credential string) models.SessionResponse {
		t.Helper()
		before := time.Now().UTC()
		w := request(http.MethodPost, "/sessions/register", `{"agent":" pi "}`, credential, http.StatusCreated)
		var session models.SessionResponse
		var fields map[string]any
		if json.Unmarshal(w.Body.Bytes(), &session) != nil || json.Unmarshal(w.Body.Bytes(), &fields) != nil || len(fields) != 6 {
			t.Fatal("session response must expose exactly six public fields")
		}
		id, err := uuid.Parse(session.ID)
		hostID, hostErr := uuid.Parse(session.HostID)
		if err != nil || id.Version() != 4 || hostErr != nil || hostID.Version() != 4 || session.Agent != "pi" || session.State != models.StateIdle || session.Summary != "" || session.UpdatedAt.Before(before) || session.UpdatedAt.After(time.Now().UTC()) || session.UpdatedAt.Location() != time.UTC {
			t.Fatalf("unexpected initial session: %+v", session)
		}

		return session
	}
	activity := func(credential string, active bool) models.HostActivityResponse {
		t.Helper()
		body := `{"active":false}`
		if active {
			body = `{"active":true}`
		}
		w := request(http.MethodPost, "/hosts/activity", body, credential, http.StatusOK)
		var response models.HostActivityResponse
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}

		return response
	}
	// Registration before any activity creates only an inactive host entry.
	a := register(first)
	b := register(first)
	if a.ID == b.ID || a.HostID != b.HostID {
		t.Fatal("repeated registration must create distinct sessions under one host")
	}
	device, err := store.Authenticate(context.Background(), auth.HashCredential(first))
	if err != nil {
		t.Fatal("host authentication failed")
	}
	if host := hosts.EnsureHost(device.ID, device.Name); host.ID != a.HostID || host.Active {
		t.Fatal("registration must allocate an inactive host")
	}
	if host := activity(first, true); host.ID != a.HostID || !host.Active {
		t.Fatal("first activity report did not reuse the registration host ID")
	}
	c := register(first)
	if host := hosts.EnsureHost(device.ID, device.Name); c.HostID != a.HostID || !host.Active {
		t.Fatal("registration changed an existing host identity or activity")
	}
	otherHost := activity(second, true)
	foreign := register(second)
	if foreign.HostID != otherHost.ID || foreign.HostID == a.HostID {
		t.Fatal("duplicate host names shared session ownership/runtime identity")
	}
	update := func(input string, want models.AgentState) {
		t.Helper()
		time.Sleep(time.Millisecond)
		before := time.Now().UTC()
		w := request(http.MethodPatch, "/sessions/"+a.ID+"/state", `{"state":"`+input+`"}`, first, http.StatusOK)
		var got models.SessionResponse
		var fields map[string]any
		if json.Unmarshal(w.Body.Bytes(), &got) != nil || json.Unmarshal(w.Body.Bytes(), &fields) != nil || len(fields) != 6 || got.State != want || got.UpdatedAt.Before(before) || got.UpdatedAt.After(time.Now().UTC()) || got.UpdatedAt.Location() != time.UTC || !got.UpdatedAt.After(a.UpdatedAt) {
			t.Fatalf("unexpected state response: %s", w.Body.String())
		}
		preserved := got
		preserved.State, preserved.UpdatedAt = a.State, a.UpdatedAt
		if preserved != a {
			t.Fatal("state update changed session identity or summary")
		}
		a = got
	}
	update("working", models.StateWorking)
	update("needs_input", models.StateNeedsInput)
	update("completed", models.StateIdle)
	update("completed", models.StateIdle)
	if host := hosts.EnsureHost(device.ID, device.Name); host.ID != a.HostID || !host.Active {
		t.Fatal("state updates changed host activity or identity")
	}
	request(http.MethodPatch, "/sessions/"+a.ID+"/state", `{"state":"working"}`, second, http.StatusNotFound)
	request(http.MethodPatch, "/sessions/"+foreign.ID+"/state", `{"state":"working"}`, first, http.StatusNotFound)
	request(http.MethodPatch, "/sessions/"+uuid.NewString()+"/state", `{"state":"working"}`, first, http.StatusNotFound)
	request(http.MethodPatch, "/sessions/not-a-uuid/state", `{"state":"working"}`, first, http.StatusBadRequest)
	for _, body := range []string{"", "{", "null", "[]", `{}`, `{"state":null}`, `{"state":""}`, `{"state":true}`, `{"state":1}`, `{"state":{}}`, `{"state":[]}`, `{"state":"idle"}`, `{"state":"paused"}`, `{"state":"needs_action"}`, `{"state":"unknown"}`, `{"state":" working"}`, `{"state":"working","extra":true}`, `{"state":"working"} {}`, `{"state":"` + strings.Repeat("x", 4096) + `"}`, `{"state":"working"}` + strings.Repeat(" ", 4096)} {
		request(http.MethodPatch, "/sessions/"+a.ID+"/state", body, first, http.StatusBadRequest)
	}
	request(http.MethodDelete, "/sessions/"+a.ID, "", second, http.StatusNotFound)
	request(http.MethodDelete, "/sessions/"+foreign.ID, "", first, http.StatusNotFound)
	for _, credential := range []string{"", "invalid", uuid.NewString(), client} {
		request(http.MethodPost, "/sessions/register", "malformed", credential, http.StatusUnauthorized)
		request(http.MethodDelete, "/sessions/not-a-uuid", "", credential, http.StatusUnauthorized)
		request(http.MethodPatch, "/sessions/not-a-uuid/state", "malformed", credential, http.StatusUnauthorized)
		request(http.MethodPatch, "/sessions/"+a.ID+"/state", "malformed", credential, http.StatusUnauthorized)
	}
	for _, body := range []string{`{}`, `{"agent":null}`, `{"agent":" "}`, `{"agent":false}`, `{"agent":"pi","host_id":"forged"}`, `{"agent":"pi"}` + strings.Repeat(" ", 4096)} {
		request(http.MethodPost, "/sessions/register", body, first, http.StatusBadRequest)
	}
	request(http.MethodDelete, "/sessions/not-a-uuid", "", first, http.StatusBadRequest)
	request(http.MethodDelete, "/sessions/"+uuid.NewString(), "", first, http.StatusNotFound)
	// Inactivity does not remove sessions; DELETE ignores any body and succeeds once.
	activity(first, false)
	update("working", models.StateWorking)
	if host := hosts.EnsureHost(device.ID, device.Name); host.Active {
		t.Fatal("state update activated an inactive host")
	}
	request(http.MethodDelete, "/sessions/"+a.ID, "ignored, not JSON", first, http.StatusNoContent)
	request(http.MethodDelete, "/sessions/"+a.ID, "", first, http.StatusNotFound)
	request(http.MethodPatch, "/sessions/"+a.ID+"/state", `{"state":"completed"}`, first, http.StatusNotFound)
	request(http.MethodDelete, "/sessions/"+foreign.ID, "", second, http.StatusNoContent)
	// Replacing only the session registry clears sessions without clearing hosts or credentials.
	manager.Close()
	sessions = runtime.NewSessionRegistry()
	manager = transports.NewAgentManager(sessions)
	t.Cleanup(manager.Close)
	handler = routes.New(store, hosts, runtime.NewClientRegistry(), sessions, manager, nil, "")
	request(http.MethodDelete, "/sessions/"+b.ID, "", first, http.StatusNotFound)
	if fresh := register(first); fresh.HostID != a.HostID || fresh.ID == b.ID {
		t.Fatal("session restart changed host identity or reused session identity")
	}
	pool.Close()
	for _, endpoint := range []struct{ method, path, body string }{{http.MethodPost, "/sessions/register", `{"agent":"pi"}`}, {http.MethodDelete, "/sessions/" + c.ID, ""}, {http.MethodPatch, "/sessions/" + c.ID + "/state", "malformed"}} {
		w := request(endpoint.method, endpoint.path, endpoint.body, first, http.StatusServiceUnavailable)
		if w.Body.String() != "{\"error\":\"host authentication unavailable\"}\n" {
			t.Fatal("database authentication failure must be generic")
		}
	}
}
