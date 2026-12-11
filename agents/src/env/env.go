// Package env loads application configuration and populates unset process environment values from .env.
package env

import (
	"errors"
	"fmt"
	"os"

	"github.com/joho/godotenv"
)

// TestDatabaseURL opts integration tests into an explicitly provided database, without loading .env.
func TestDatabaseURL() string {
	return os.Getenv("TEST_DATABASE_URL")
}

type Config struct {
	DatabaseURL string
}

// Load reads an optional local .env, with process environment values taking precedence.
func Load() (Config, error) {
	err := godotenv.Load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("read .env: %w", err)
	}

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}

	return Config{DatabaseURL: databaseURL}, nil
}
