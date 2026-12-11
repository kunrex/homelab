package persistance

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kunrex/homelab/agents/src/models"
)

// DeviceStore persists enrollment identities and hashes, never raw credentials.
type DeviceStore struct {
	pool *pgxpool.Pool
}

func NewDeviceStore(pool *pgxpool.Pool) *DeviceStore {
	return &DeviceStore{pool: pool}
}

// DeviceIdentity is internal enrollment data, never an API response.
type DeviceIdentity struct {
	ID           uuid.UUID           `json:"-"`
	Name         string              `json:"-"`
	Kind         models.DeviceKind   `json:"-"`
	Capabilities models.Capabilities `json:"-"`
}

// Enroll creates a separate enrollment even when another device uses the same name.
func (s *DeviceStore) Enroll(ctx context.Context, name string, kind models.DeviceKind, capabilities models.Capabilities, hash [32]byte) error {
	_, err := s.pool.Exec(ctx, "INSERT INTO devices (id, name, kind, capabilities, credential_hash) VALUES ($1, $2, $3, $4, $5)", uuid.NewString(), name, kind, capabilities, hash[:])

	return err
}

// Authenticate returns the internal enrollment identity, not a public runtime ID.
func (s *DeviceStore) Authenticate(ctx context.Context, hash [32]byte) (DeviceIdentity, error) {
	var device DeviceIdentity
	err := s.pool.QueryRow(ctx, "SELECT id, name, kind, capabilities FROM devices WHERE credential_hash = $1", hash[:]).Scan(&device.ID, &device.Name, &device.Kind, &device.Capabilities)

	return device, err
}

// ReplaceCapabilities replaces the client's entire bitmap without changing its identity.
func (s *DeviceStore) ReplaceCapabilities(ctx context.Context, id uuid.UUID, capabilities models.Capabilities) error {
	var updated uuid.UUID
	err := s.pool.QueryRow(ctx, "UPDATE devices SET capabilities = $2 WHERE id = $1 AND kind = 'client' RETURNING id", id, capabilities).Scan(&updated)

	return err
}
