package persistance

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/kunrex/homelab/agents/src/migrations"
)

// Init opens a pool and verifies connectivity without applying migrations.
func Init(databaseURL string) (*pgxpool.Pool, error) {
	if databaseURL == "" {
		return nil, fmt.Errorf("database connection is required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("initialize Postgres pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()

		return nil, fmt.Errorf("ping Postgres: %w", err)
	}

	return pool, nil
}

// Setup applies pending embedded SQL migrations to an existing database.
func Setup(pool *pgxpool.Pool) error {
	// Closing the temporary SQL adapter releases its resources, not the caller's pool.
	adapter := stdlib.OpenDBFromPool(pool)
	// Migrations are not constrained by the connection-check timeout.
	err := migrations.Apply(adapter)
	_ = adapter.Close()
	if err != nil {
		return fmt.Errorf("apply Postgres migrations: %w", err)
	}

	return nil
}
