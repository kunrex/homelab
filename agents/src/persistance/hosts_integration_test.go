package persistance_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/env"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/runtime"
)

// integrationPool isolates all test tables in a unique schema, never a shared production schema.
func integrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := unmigratedIntegrationPool(t)
	for range 2 {
		if err := persistance.Setup(pool); err != nil {
			t.Fatal("cannot apply integration migrations")
		}
	}
	var versions int64
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM goose_db_version WHERE version_id IN (1, 2, 3) AND is_applied").Scan(&versions); err != nil || versions != 3 {
		t.Fatal("initial migration was not tracked exactly once")
	}

	return pool
}

// unmigratedIntegrationPool connects to a fresh isolated schema without running Setup.
func unmigratedIntegrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	databaseURL := env.TestDatabaseURL()
	if databaseURL == "" {
		t.Skip("PostgreSQL integration skipped: TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal("invalid TEST_DATABASE_URL")
	}
	t.Cleanup(admin.Close)
	schema := "host_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	quotedSchema := `"` + schema + `"` // Generated UUID characters only, never user input.
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+quotedSchema); err != nil {
		t.Fatal("cannot create integration test schema")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+quotedSchema+" CASCADE"); err != nil {
			t.Error("cannot clean up integration test schema")
		}
	})
	isolatedURL := databaseURL
	if strings.HasPrefix(isolatedURL, "postgres://") || strings.HasPrefix(isolatedURL, "postgresql://") {
		parsed, err := url.Parse(isolatedURL)
		if err != nil {
			t.Fatal("invalid integration database URL")
		}
		query := parsed.Query()
		query.Set("search_path", schema)
		parsed.RawQuery = query.Encode()
		isolatedURL = parsed.String()
	} else {
		isolatedURL += " search_path=" + schema
	}
	pool, err := persistance.Init(isolatedURL)
	if err != nil {
		t.Fatal("cannot initialize integration schema")
	}
	t.Cleanup(pool.Close)
	// Connection initialization alone must also be repeatable.
	again, err := persistance.Init(isolatedURL)
	if err != nil {
		t.Fatal("repeated initialization failed")
	}
	again.Close()

	return pool
}

func TestInitDoesNotMigrateIntegration(t *testing.T) {
	pool := unmigratedIntegrationPool(t)
	ctx := context.Background()
	var tables int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema()").Scan(&tables); err != nil || tables != 0 {
		t.Fatal("Init must not create schema tables or Goose metadata")
	}
	for range 2 {
		if err := persistance.Setup(pool); err != nil {
			t.Fatal("Setup failed")
		}
	}
	var versions int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM goose_db_version WHERE version_id IN (1, 2, 3) AND is_applied").Scan(&versions); err != nil || versions != 3 {
		t.Fatal("Setup must apply all migrations exactly once and leave the pool open")
	}
}

func TestHostEndpointsIntegration(t *testing.T) {
	pool := integrationPool(t)
	store := persistance.NewDeviceStore(pool)
	handler := newIntegrationRouter(store, runtime.NewHostRegistry(), runtime.NewClientRegistry(), runtime.NewSessionRegistry(), nil, nil, "")
	request := func(handler http.Handler, path, body, credential string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		if credential != "" {
			r.Header.Set("Authorization", "Bearer "+credential)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("%s: got %d %s, want %d", path, w.Code, w.Body.String(), status)
		}

		return w
	}
	enroll := func() string {
		t.Helper()
		w := request(handler, "/hosts/register", `{"name":" laptop "}`, "", http.StatusCreated)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("enrollment credential response must not be cached")
		}
		var response map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || len(response) != 1 {
			t.Fatal("enrollment must return only the credential")
		}
		id, err := uuid.Parse(response["credential"])
		if err != nil || id.Version() != 4 {
			t.Fatal("credential is not UUIDv4")
		}

		return response["credential"]
	}
	first, second := enroll(), enroll()
	if first == second {
		t.Fatal("duplicate names reused credentials")
	}
	ctx := context.Background()
	var count int64
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM devices").Scan(&count); err != nil || count != 2 {
		t.Fatal("duplicate names did not create separate enrollments")
	}
	hash := auth.HashCredential(first)
	if device, err := store.Authenticate(ctx, hash); err != nil || device.Kind != models.DeviceHost || device.Capabilities != 0 {
		t.Fatal("host enrollment must retain its role and zero capabilities")
	}
	var stored struct {
		CredentialHash []byte
		Name           string
	}
	if err := pool.QueryRow(ctx, "SELECT credential_hash, name FROM devices WHERE credential_hash = $1", hash[:]).Scan(&stored.CredentialHash, &stored.Name); err != nil || !bytes.Equal(stored.CredentialHash, hash[:]) || bytes.Equal(stored.CredentialHash, []byte(first)) || stored.Name != "laptop" {
		t.Fatal("stored credential is not a SHA256 hash with trimmed name")
	}
	activity := func(handler http.Handler, credential, body string) models.HostActivityResponse {
		t.Helper()
		w := request(handler, "/hosts/activity", body, credential, http.StatusOK)
		var host models.HostActivityResponse
		var fields map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &host); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(w.Body.Bytes(), &fields); err != nil || len(fields) != 3 {
			t.Fatal("activity exposed fields beyond id, name, active")
		}

		return host
	}
	a := activity(handler, first, `{"active":false}`)
	b := activity(handler, second, `{"active":true}`)
	id, err := uuid.Parse(a.ID)
	if err != nil || id.Version() != 4 || a.ID == b.ID || a.Active || !b.Active || a.Name != "laptop" {
		t.Fatal("unexpected runtime identities/activity")
	}
	for _, body := range []string{`{"active":true}`, `{"active":false}`} {
		if host := activity(handler, first, body); host.ID != a.ID {
			t.Fatal("activity toggle changed runtime ID")
		}
	}
	if host := activity(handler, second, `{"active":true}`); host.ID != b.ID || !host.Active {
		t.Fatal("one host modified another host")
	}
	for _, body := range []string{"", "{", "null", "[]", `{}`, `{"active":null}`, `{"active":"false"}`, `{"active":false} {}`, `{"active":true,"id":"` + b.ID + `"}`, `{"active":false}` + strings.Repeat(" ", 4096)} {
		request(handler, "/hosts/activity", body, first, http.StatusBadRequest)
	}
	for _, credential := range []string{"", "invalid", uuid.NewString()} {
		request(handler, "/hosts/activity", "malformed", credential, http.StatusUnauthorized)
	}
	// New runtime, same persistent credentials: no re-enrollment and no retained activity/ID.
	restarted := newIntegrationRouter(persistance.NewDeviceStore(pool), runtime.NewHostRegistry(), runtime.NewClientRegistry(), runtime.NewSessionRegistry(), nil, nil, "")
	if host := activity(restarted, first, `{"active":false}`); host.ID == a.ID || host.Active {
		t.Fatal("restart retained runtime identity or activity")
	}
	// Removing a test enrollment immediately invalidates its credential (no auth cache).
	if _, err := pool.Exec(ctx, "DELETE FROM devices WHERE credential_hash = $1", hash[:]); err != nil {
		t.Fatal("cannot remove isolated test enrollment")
	}
	request(handler, "/hosts/activity", `{"active":true}`, first, http.StatusUnauthorized)
	activity(handler, second, `{"active":false}`)
	// A database failure is not reported as an unknown credential; SQL/errors remain private.
	pool.Close()
	w := request(handler, "/hosts/activity", `{"active":true}`, second, http.StatusServiceUnavailable)
	if strings.Contains(w.Body.String(), second) || strings.Contains(w.Body.String(), "pool") {
		t.Fatal("authentication error leaked storage or credential details")
	}
	request(handler, "/hosts/register", `{"name":"laptop"}`, "", http.StatusInternalServerError)
}
