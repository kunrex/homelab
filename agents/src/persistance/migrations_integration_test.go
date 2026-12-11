package persistance_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/migrations"
	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/pressly/goose/v3"
)

func TestLegacyEnrollmentMigrationIntegration(t *testing.T) {
	db := integrationPool(t)
	ctx := context.Background()
	store := persistance.NewDeviceStore(db)
	hash := auth.HashCredential(uuid.NewString())
	if err := store.Enroll(ctx, "legacy host", models.DeviceHost, 0, hash); err != nil {
		t.Fatal(err)
	}
	before, err := store.Authenticate(ctx, hash)
	if err != nil || before.ID == uuid.Nil || before.Name != "legacy host" {
		t.Fatalf("enrollment lookup: %+v, %v", before, err)
	}
	var createdAt time.Time
	if err := db.QueryRow(ctx, "SELECT created_at FROM devices WHERE id = $1", before.ID).Scan(&createdAt); err != nil {
		t.Fatal(err)
	}
	adapter := stdlib.OpenDBFromPool(db)
	defer adapter.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, adapter, os.DirFS("../migrations"))
	if err != nil {
		t.Fatal(err)
	}
	// Recreate the previous unversioned schema using the actual Down migration.
	if _, err := provider.DownTo(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "DROP TABLE goose_db_version"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrations.Apply(adapter); err != nil {
			t.Fatal(err)
		}
	}
	if err := adapter.Close(); err != nil {
		t.Fatal(err)
	}
	// Closing the adapter leaves the pool usable, with all legacy enrollment data intact.
	if got, err := store.Authenticate(ctx, hash); err != nil || got != before || got.Kind != models.DeviceHost || got.Capabilities != 0 {
		t.Fatal("migration changed the existing enrollment")
	}
	var gotTime time.Time
	var gotHash []byte
	if err := db.QueryRow(ctx, "SELECT created_at, credential_hash FROM devices WHERE id = $1", before.ID).Scan(&gotTime, &gotHash); err != nil || !gotTime.Equal(createdAt) || !bytes.Equal(gotHash, hash[:]) {
		t.Fatal("migration changed timestamp or hash")
	}
	var versions int64
	if err := db.QueryRow(ctx, "SELECT count(*) FROM goose_db_version WHERE version_id IN (1, 2, 3) AND is_applied").Scan(&versions); err != nil || versions != 3 {
		t.Fatal("legacy schema migrations were not tracked exactly once")
	}
	if err := store.Enroll(ctx, "duplicate hash", models.DeviceHost, 0, hash); err == nil {
		t.Fatal("schema accepted duplicate credential hashes")
	}
	if _, err := store.Authenticate(ctx, auth.HashCredential("unknown")); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("unknown credential error = %v", err)
	}
	if _, err := auth.AuthenticateHost(ctx, store, "Bearer "+uuid.NewString()); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatalf("unknown credential was not mapped to unauthorized: %v", err)
	}
}

func TestDeviceConstraintsAndRollbackIntegration(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	store := persistance.NewDeviceStore(pool)
	for _, test := range []struct {
		kind models.DeviceKind
		caps models.Capabilities
	}{
		{"other", 0}, {models.DeviceHost, models.CanNotify}, {models.DeviceClient, 8},
	} {
		if err := store.Enroll(ctx, "invalid", test.kind, test.caps, auth.HashCredential(uuid.NewString())); err == nil {
			t.Fatalf("accepted invalid device: %+v", test)
		}
	}
	if _, err := pool.Exec(ctx, "INSERT INTO devices (id, name, credential_hash, kind, capabilities) VALUES ($1, 'negative', $2, 'client', -1)", uuid.New(), []byte("negative")); err == nil {
		t.Fatal("accepted negative capabilities")
	}
	hash := auth.HashCredential(uuid.NewString())
	if err := store.Enroll(ctx, "client", models.DeviceClient, 7, hash); err != nil {
		t.Fatal(err)
	}
	before, err := store.Authenticate(ctx, hash)
	if err != nil {
		t.Fatal(err)
	}
	adapter := stdlib.OpenDBFromPool(pool)
	defer adapter.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, adapter, os.DirFS("../migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Down(ctx); err == nil {
		t.Fatal("rollback silently removed or converted a client")
	}
	if after, err := store.Authenticate(ctx, hash); err != nil || after != before {
		t.Fatal("failed rollback changed client enrollment")
	}
}
