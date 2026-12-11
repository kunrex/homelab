package migrations

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestEmbeddedMigration(t *testing.T) {
	entries, err := files.ReadDir(".")
	if err != nil || len(entries) != 3 || entries[0].Name() != "00001_create_host_enrollments.sql" || entries[1].Name() != "00002_devices.sql" || entries[2].Name() != "00003_client_priorities.sql" {
		t.Fatalf("unexpected embedded migrations: %v, %v", entries, err)
	}
	data, err := files.ReadFile(entries[0].Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"-- +goose Up", "CREATE TABLE IF NOT EXISTS host_enrollments", "id UUID PRIMARY KEY", "name TEXT NOT NULL", "credential_hash BYTEA NOT NULL UNIQUE", "created_at TIMESTAMPTZ NOT NULL DEFAULT now()", "-- +goose Down", "DROP TABLE host_enrollments;"} {
		if !strings.Contains(string(data), fragment) {
			t.Fatalf("embedded migration missing %q", fragment)
		}
	}
	data, err = files.ReadFile(entries[1].Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"-- +goose Up", "RENAME TO devices", "kind TEXT NOT NULL DEFAULT 'host'", "CHECK (kind IN ('host', 'client'))", "capabilities INTEGER NOT NULL DEFAULT 0", "capabilities >= 0 AND (capabilities & 7) = capabilities", "-- +goose Down", "RAISE EXCEPTION", "RENAME TO host_enrollments"} {
		if !strings.Contains(string(data), fragment) {
			t.Fatalf("devices migration missing %q", fragment)
		}
	}
	data, err = files.ReadFile(entries[2].Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY", "priority BIGINT NOT NULL UNIQUE CHECK (priority >= 0)", "device_ref UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE", "row_number() OVER (ORDER BY created_at, id) - 1", "WHERE kind = 'client'", "-- +goose Down", "DROP TABLE client_priorities;"} {
		if !strings.Contains(string(data), fragment) {
			t.Fatalf("priority migration missing %q", fragment)
		}
	}
	// Provider construction validates versioned discovery without connecting to a database.
	if _, err := goose.NewProvider(goose.DialectPostgres, new(sql.DB), files); err != nil {
		t.Fatalf("cannot discover embedded migrations: %v", err)
	}
}
