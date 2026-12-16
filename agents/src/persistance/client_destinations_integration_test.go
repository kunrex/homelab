package persistance_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/routes"
	"github.com/kunrex/homelab/agents/src/routing"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

func TestGlobalClientDestinationsIntegration(t *testing.T) {
	pool := integrationPool(t)
	store := persistance.NewDeviceStore(pool)
	clients := runtime.NewClientRegistry()
	manager := transports.NewClientManager()
	defer manager.Close()
	destinations := &runtime.ClientDestinations{}
	selector := routing.NewClientSelector(store, clients, manager, destinations)
	manager.SetChangeHandler(selector.LifecycleChanged)
	handler := routes.New(store, runtime.NewHostRegistry(), clients, runtime.NewSessionRegistry(), nil, manager, selector, "admin", nil, nil)
	request := func(method, path, body, token string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}

		return w
	}
	enroll := func(capabilities int) (string, persistance.DeviceIdentity) {
		t.Helper()
		w := request(http.MethodPost, "/clients/register", fmt.Sprintf(`{"name":"client","capabilities":%d}`, capabilities), "", http.StatusCreated)
		var response models.RegisterClientResponse
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		identity, err := store.Authenticate(context.Background(), auth.HashCredential(response.Credential))
		if err != nil {
			t.Fatal(err)
		}

		return response.Credential, identity
	}
	available := func(credential string, value bool) string {
		t.Helper()
		w := request(http.MethodPost, "/clients/availability", fmt.Sprintf(`{"available":%t}`, value), credential, http.StatusOK)
		var response models.ClientAvailabilityResponse
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}

		return response.ID
	}
	check := func(notification, action string) {
		t.Helper()
		if got := destinations.Current(); got.NotificationClientID != notification || got.ActionClientID != action {
			t.Fatalf("destinations: %+v; want %q / %q", got, notification, action)
		}
	}
	history, _ := enroll(2)
	notify, notifyDevice := enroll(1)
	action, _ := enroll(4)
	both, bothDevice := enroll(5)
	historyID := available(history, true)
	notifyID := available(notify, true)
	actionID := available(action, true)
	bothID := available(both, true)
	if notifyID == notifyDevice.ID.String() || bothID == bothDevice.ID.String() {
		t.Fatal("public identity reused enrollment identity")
	}
	check("", "") // Available without a subscription is insufficient.
	for _, id := range []string{historyID, notifyID, actionID, bothID} {
		if _, err := manager.Subscribe(id); err != nil {
			t.Fatal(err)
		}
	}
	check(notifyID, actionID)
	available(notify, false)
	check(bothID, actionID)
	available(notify, true)
	check(notifyID, actionID)
	request(http.MethodPatch, "/clients/capabilities", `{"capabilities":0}`, notify, http.StatusOK)
	check(bothID, actionID) // DB bitmap, not the registry's earlier authenticated bitmap.
	request(http.MethodPatch, "/clients/capabilities", `{"capabilities":1}`, notify, http.StatusOK)
	check(notifyID, actionID)
	for range 3 {
		request(http.MethodPost, "/admin/clients/"+bothDevice.ID.String()+"/push_up", "", "admin", http.StatusNoContent)
	}
	check(bothID, bothID)
	request(http.MethodPost, "/admin/clients/"+bothDevice.ID.String()+"/push_down", "", "admin", http.StatusNoContent)
	check(bothID, bothID) // Only history precedes it.
	request(http.MethodPost, "/admin/clients/"+bothDevice.ID.String()+"/push_down", "", "admin", http.StatusNoContent)
	check(notifyID, bothID)
	// Independent subscriptions retain connection eligibility until the last closes.
	isolatedClients := runtime.NewClientRegistry()
	isolatedManager := transports.NewClientManager()
	defer isolatedManager.Close()
	isolatedDestinations := &runtime.ClientDestinations{}
	isolated := routing.NewClientSelector(store, isolatedClients, isolatedManager, isolatedDestinations)
	isolatedManager.SetChangeHandler(isolated.LifecycleChanged)
	restarted := isolatedClients.ReportAvailability(notifyDevice.ID, "client", 0, true)
	if restarted.ID == notifyID {
		t.Fatal("restart reused runtime ID")
	}
	first, _ := isolatedManager.Subscribe(restarted.ID)
	second, _ := isolatedManager.Subscribe(restarted.ID)
	if got := isolatedDestinations.Current(); got.NotificationClientID != restarted.ID || got.ActionClientID != "" {
		t.Fatalf("restart join: %+v", got)
	}
	first.Close()
	if isolatedDestinations.Current().NotificationClientID != restarted.ID {
		t.Fatal("one subscription removed another")
	}
	second.Close()
	if !reflect.DeepEqual(isolatedDestinations.Current(), runtime.DestinationSnapshot{}) {
		t.Fatal("last disconnect retained destination")
	}
	// Capability changes before runtime allocation still refresh without allocating.
	fresh, _ := enroll(5)
	before := len(clients.Snapshot())
	request(http.MethodPatch, "/clients/capabilities", `{"capabilities":0}`, fresh, http.StatusOK)
	if len(clients.Snapshot()) != before {
		t.Fatal("capability replacement allocated runtime identity")
	}
	pool.Close()
	if err := selector.Refresh(context.Background()); err == nil {
		t.Fatal("expected closed database failure")
	}
	check("", "")
}
