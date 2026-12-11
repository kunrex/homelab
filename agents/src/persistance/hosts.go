package persistance

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// HostStore persists enrollment identities and hashes, never raw credentials.
type HostStore struct {
	pool *pgxpool.Pool
}

func NewHostStore(pool *pgxpool.Pool) *HostStore {
	return &HostStore{pool: pool}
}

// Enroll creates a separate enrollment even when another device uses the same name.
func (s *HostStore) Enroll(ctx context.Context, name string, hash [32]byte) error {
	_, err := s.pool.Exec(ctx, "INSERT INTO host_enrollments (id, name, credential_hash) VALUES ($1, $2, $3)", uuid.NewString(), name, hash[:])

	return err
}

// Authenticate returns the internal enrollment identity; it is not a public host ID.
func (s *HostStore) Authenticate(ctx context.Context, hash [32]byte) (uuid.UUID, string, error) {
	var id uuid.UUID
	var name string
	err := s.pool.QueryRow(ctx, "SELECT id, name FROM host_enrollments WHERE credential_hash = $1", hash[:]).Scan(&id, &name)

	return id, name, err
}
