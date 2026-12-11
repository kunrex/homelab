package persistance

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kunrex/homelab/agents/src/models"
)

// All application priority mutations take this transaction lock before reading slots.
// The fixed key is scoped to client_priorities, not individual devices or hub processes.
const clientPrioritiesLock int64 = 0x636c7072696f

// ClientPriority is persisted configuration, separate from ephemeral runtime clients.
type ClientPriority struct {
	DeviceID     uuid.UUID
	Name         string
	Capabilities models.Capabilities
	Priority     int64
}

// ListClientPriorities returns clients in ascending (highest preference first) slot order.
func (s *DeviceStore) ListClientPriorities(ctx context.Context) ([]ClientPriority, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.id, d.name, d.capabilities, p.priority
		FROM client_priorities p JOIN devices d ON d.id = p.device_ref
		WHERE d.kind = 'client' ORDER BY p.priority`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	clients := make([]ClientPriority, 0)
	for rows.Next() {
		var client ClientPriority
		if err := rows.Scan(&client.DeviceID, &client.Name, &client.Capabilities, &client.Priority); err != nil {
			return nil, err
		}
		clients = append(clients, client)
	}

	return clients, rows.Err()
}

// MoveClientPriority swaps only device references with the nearest occupied slot.
// Boundary moves succeed without writes; missing clients return pgx.ErrNoRows.
func (s *DeviceStore) MoveClientPriority(ctx context.Context, deviceID uuid.UUID, up bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", clientPrioritiesLock); err != nil {
		return err
	}

	var id, priority int64
	if err := tx.QueryRow(ctx, `SELECT p.id, p.priority FROM client_priorities p
		JOIN devices d ON d.id = p.device_ref WHERE p.device_ref = $1 AND d.kind = 'client'
		ORDER BY p.priority LIMIT 1`, deviceID).Scan(&id, &priority); err != nil {
		return err
	}

	query := `SELECT p.id, p.device_ref FROM client_priorities p JOIN devices d ON d.id = p.device_ref
		WHERE d.kind = 'client' AND p.priority > $1 ORDER BY p.priority ASC LIMIT 1`
	if up {
		query = `SELECT p.id, p.device_ref FROM client_priorities p JOIN devices d ON d.id = p.device_ref
			WHERE d.kind = 'client' AND p.priority < $1 ORDER BY p.priority DESC LIMIT 1`
	}

	var neighborID int64
	var neighborRef uuid.UUID
	err = tx.QueryRow(ctx, query, priority).Scan(&neighborID, &neighborRef)
	if errors.Is(err, pgx.ErrNoRows) {
		return tx.Commit(ctx)
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE client_priorities SET device_ref = CASE id WHEN $1 THEN $3::uuid ELSE $4::uuid END WHERE id IN ($1, $2)`, id, neighborID, neighborRef, deviceID); err != nil {
		return err
	}

	return tx.Commit(ctx)
}
