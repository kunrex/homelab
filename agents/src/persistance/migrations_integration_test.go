package persistance_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/kunrex/homelab/agents/src/auth"
	"github.com/kunrex/homelab/agents/src/migrations"
	"github.com/kunrex/homelab/agents/src/persistance"
)

func TestLegacyEnrollmentMigrationIntegration(t *testing.T) {
	db := integrationPool(t)
	ctx := context.Background()
	store := persistance.NewHostStore(db)
	hash := auth.HashCredential(uuid.NewString())
	if err := store.Enroll(ctx, "legacy host", hash); err != nil {
		t.Fatal(err)
	}
	id, name, err := store.Authenticate(ctx, hash)
	if err != nil || id == uuid.Nil || name != "legacy host" {
		t.Fatalf("enrollment lookup: %v, %q, %v", id, name, err)
	}
	// Simulate the previous unversioned schema, including an existing enrollment.
	if _, err := db.Exec(ctx, "DROP TABLE goose_db_version"); err != nil {
		t.Fatal(err)
	}
	adapter := stdlib.OpenDBFromPool(db)
	for range 2 {
		if err := migrations.Apply(adapter); err != nil {
			_ = adapter.Close()
			t.Fatal(err)
		}
	}
	if err := adapter.Close(); err != nil {
		t.Fatal(err)
	}
	// Closing the migration adapter must leave the caller-owned pool usable.
	if got, gotName, err := store.Authenticate(ctx, hash); err != nil || got != id || gotName != name {
		t.Fatal("migration changed the existing enrollment or hash")
	}
	var versions int64
	if err := db.QueryRow(ctx, "SELECT count(*) FROM goose_db_version WHERE version_id = 1 AND is_applied").Scan(&versions); err != nil || versions != 1 {
		t.Fatal("legacy schema migration was not tracked exactly once")
	}
	if err := store.Enroll(ctx, "duplicate hash", hash); err == nil {
		t.Fatal("schema accepted duplicate credential hashes")
	}
	if _, _, err := store.Authenticate(ctx, auth.HashCredential("unknown")); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("unknown credential error = %v", err)
	}
	if _, err := auth.AuthenticateHost(ctx, store, "Bearer "+uuid.NewString()); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatalf("unknown credential was not mapped to unauthorized: %v", err)
	}
}
