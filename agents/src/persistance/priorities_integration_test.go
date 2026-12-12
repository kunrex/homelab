package persistance_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/migrations"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/routes"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/pressly/goose/v3"
)

func TestPriorityEndpointsIntegration(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	store := persistance.NewDeviceStore(pool)
	const token = "separate-admin-secret"
	handler := routes.New(store, runtime.NewHostRegistry(), runtime.NewClientRegistry(), runtime.NewSessionRegistry(), nil, nil, token)
	request := func(method, path, credential string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Authorization", "Bearer "+credential)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s, want %d", method, path, w.Code, w.Body.String(), status)
		}
		if status == 204 && w.Body.Len() != 0 {
			t.Fatal("move response must have no body")
		}

		return w
	}
	list := func() []models.AdminClientResponse {
		t.Helper()
		w := request("GET", "/admin/clients", token, 200)
		var response models.AdminClientsResponse
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Clients == nil {
			t.Fatalf("invalid list response: %s", w.Body.String())
		}

		return response.Clients
	}
	if got := list(); len(got) != 0 {
		t.Fatal("new schema has priorities")
	}
	enroll := func(name string, kind models.DeviceKind) (uuid.UUID, string) {
		t.Helper()
		credential := uuid.NewString()
		hash := auth.HashCredential(credential)
		if err := store.Enroll(ctx, name, kind, 0, hash); err != nil {
			t.Fatal(err)
		}
		device, err := store.Authenticate(ctx, hash)
		if err != nil {
			t.Fatal(err)
		}

		return device.ID, credential
	}
	a, clientToken := enroll("a", models.DeviceClient)
	b, _ := enroll("b", models.DeviceClient)
	c, _ := enroll("c", models.DeviceClient)
	host, hostToken := enroll("host", models.DeviceHost)
	for _, credential := range []string{clientToken, hostToken, uuid.NewString()} {
		request("GET", "/admin/clients", credential, 401)
		request("POST", "/admin/clients/"+a.String()+"/push_up", credential, 401)
		request("POST", "/admin/clients/"+a.String()+"/push_down", credential, 401)
	}
	identity, err := auth.AuthenticateClient(ctx, store, "Bearer "+clientToken)
	if err != nil {
		t.Fatal(err)
	}
	public := identity.ReportAvailability(runtime.NewClientRegistry(), false)
	for _, id := range []string{host.String(), uuid.NewString(), public.ID} {
		request("POST", "/admin/clients/"+id+"/push_up", token, 404)
		request("POST", "/admin/clients/"+id+"/push_down", token, 404)
	}
	slots := func() map[int64]int64 {
		t.Helper()
		rows, err := pool.Query(ctx, "SELECT id, priority FROM client_priorities")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		result := make(map[int64]int64)
		for rows.Next() {
			var id, priority int64
			if err := rows.Scan(&id, &priority); err != nil {
				t.Fatal(err)
			}
			result[id] = priority
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}

		return result
	}
	before := slots()
	assertOrder := func(ids ...uuid.UUID) {
		t.Helper()
		got := list()
		if len(got) != len(ids) {
			t.Fatalf("list length = %d, want %d", len(got), len(ids))
		}
		for i, id := range ids {
			if got[i].DeviceID != id.String() || (i > 0 && got[i].Priority <= got[i-1].Priority) || got[i].Name == "host" {
				t.Fatalf("unexpected ordered response: %+v", got)
			}
		}
	}
	assertOrder(a, b, c)
	if got := list(); got[0].Priority != 0 || got[1].Priority != 1 || got[2].Priority != 2 {
		t.Fatal("enrollments did not append consecutively")
	}
	for _, move := range []struct {
		id        uuid.UUID
		direction string
	}{
		{a, "push_up"}, {c, "push_down"}, {c, "push_up"},
	} {
		request("POST", "/admin/clients/"+move.id.String()+"/"+move.direction, token, 204)
	}
	assertOrder(a, c, b)
	request("POST", "/admin/clients/"+a.String()+"/push_down", token, 204)
	assertOrder(c, a, b)
	if !reflect.DeepEqual(before, slots()) {
		t.Fatal("swap changed slot identities or priorities")
	}
	// Cascading deletion leaves a gap; swaps find the occupied neighbor, not priority +/- 1.
	if _, err := pool.Exec(ctx, "DELETE FROM devices WHERE id = $1", a); err != nil {
		t.Fatal(err)
	}
	request("POST", "/admin/clients/"+b.String()+"/push_up", token, 204)
	assertOrder(b, c)
	d, _ := enroll("d", models.DeviceClient)
	assertOrder(b, c, d)
	if got := list(); got[2].Priority != 3 {
		t.Fatal("new client did not append at max+1")
	}
	if err := store.ReplaceCapabilities(ctx, b, 7); err != nil {
		t.Fatal(err)
	}
	if got := list(); got[0].Capabilities != 7 || got[0].Name != "b" {
		t.Fatal("list did not load current persisted client metadata")
	}
	// New router/registries retain the same persistent IDs and ordering.
	handler = routes.New(store, runtime.NewHostRegistry(), runtime.NewClientRegistry(), runtime.NewSessionRegistry(), nil, nil, token)
	assertOrder(b, c, d)
	// The schema deliberately permits repeated device_ref values (application enrollment adds once).
	if _, err := pool.Exec(ctx, "INSERT INTO client_priorities (priority, device_ref) VALUES (99, $1)", b); err != nil {
		t.Fatalf("device_ref must not be unique: %v", err)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM client_priorities WHERE priority = 99"); err != nil {
		t.Fatal(err)
	}
	pool.Close()
	request("GET", "/admin/clients", token, 503)
	request("POST", "/admin/clients/"+b.String()+"/push_down", token, 503)
}

func TestPriorityBackfillIntegration(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	adapter := stdlib.OpenDBFromPool(pool)
	defer adapter.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, adapter, os.DirFS("../migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatal(err)
	}
	ids := []string{"00000000-0000-4000-8000-000000000002", "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000003"}
	for i, id := range ids {
		// First two clients tie on created_at; the third is older but inserted last.
		date := time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC)
		if i == 2 {
			date = date.AddDate(0, 0, -1)
		}
		if _, err := pool.Exec(ctx, "INSERT INTO devices (id, name, credential_hash, kind, created_at) VALUES ($1, 'legacy', $2, 'client', $3::date)", id, []byte(id), date); err != nil {
			t.Fatal(err)
		}
	}
	if err := persistance.NewDeviceStore(pool).Enroll(ctx, "host", models.DeviceHost, 0, auth.HashCredential(uuid.NewString())); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(adapter); err != nil {
		t.Fatal(err)
	}
	clients, err := persistance.NewDeviceStore(pool).ListClientPriorities(ctx)
	if err != nil || len(clients) != 3 {
		t.Fatalf("backfill = %+v, %v", clients, err)
	}
	for i, want := range []string{ids[2], ids[1], ids[0]} {
		if clients[i].DeviceID.String() != want || clients[i].Priority != int64(i) {
			t.Fatalf("incorrect deterministic backfill: %+v", clients)
		}
	}
}

func TestPriorityEnrollmentRollbackIntegration(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	// Fail only slot insertion: the preceding device insert must roll back with it.
	if _, err := pool.Exec(ctx, `CREATE FUNCTION reject_priority() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test failure'; END $$;
		CREATE TRIGGER reject_priority BEFORE INSERT ON client_priorities FOR EACH ROW EXECUTE FUNCTION reject_priority()`); err != nil {
		t.Fatal(err)
	}
	store := persistance.NewDeviceStore(pool)
	if err := store.Enroll(ctx, "failed client", models.DeviceClient, 0, auth.HashCredential(uuid.NewString())); err == nil {
		t.Fatal("enrollment succeeded despite failed slot insert")
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM devices").Scan(&count); err != nil || count != 0 {
		t.Fatal("failed priority insertion left an orphan enrollment")
	}
	if err := store.Enroll(ctx, "host", models.DeviceHost, 0, auth.HashCredential(uuid.NewString())); err != nil {
		t.Fatal("host enrollment attempted a priority insertion")
	}
}

func TestConcurrentPriorityMutationsIntegration(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	store := persistance.NewDeviceStore(pool)
	hash := auth.HashCredential(uuid.NewString())
	if err := store.Enroll(ctx, "seed", models.DeviceClient, 0, hash); err != nil {
		t.Fatal(err)
	}
	seed, err := store.Authenticate(ctx, hash)
	if err != nil {
		t.Fatal(err)
	}
	const n = 20
	var wg sync.WaitGroup
	errors := make(chan error, n*2)
	for i := range n {
		wg.Add(2)
		go func() {
			defer wg.Done()
			errors <- store.Enroll(ctx, fmt.Sprintf("client-%d", i), models.DeviceClient, 0, auth.HashCredential(uuid.NewString()))
		}()
		go func() {
			defer wg.Done()
			errors <- store.MoveClientPriority(ctx, seed.ID, i%2 == 0)
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
	var slots, distinctDevices, distinctPriorities, devices int
	var minPriority, maxPriority int64
	if err := pool.QueryRow(ctx, `SELECT count(*), count(DISTINCT device_ref), count(DISTINCT priority), min(priority), max(priority) FROM client_priorities`).Scan(&slots, &distinctDevices, &distinctPriorities, &minPriority, &maxPriority); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM devices WHERE kind = 'client'").Scan(&devices); err != nil {
		t.Fatal(err)
	}
	if slots != n+1 || devices != slots || distinctDevices != slots || distinctPriorities != slots || minPriority != 0 || maxPriority != n {
		t.Fatalf("concurrent mutations lost/duplicated slots: %d %d %d %d [%d,%d]", slots, devices, distinctDevices, distinctPriorities, minPriority, maxPriority)
	}
}
