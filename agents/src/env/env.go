// Package env loads application configuration and populates unset process environment values from .env.
package env

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

// TestDatabaseURL opts integration tests into an explicitly provided database, without loading .env.
func TestDatabaseURL() string {
	return os.Getenv("TEST_DATABASE_URL")
}

type Config struct {
	DatabaseURL string
	AdminToken  string
}

// Load reads an optional local .env, with process environment values taking precedence.
func Load() (Config, error) {
	err := godotenv.Load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, errors.New("read .env: invalid or unreadable configuration")
	}

	for _, key := range []string{"PGHOST", "PGUSER", "PGPASSWORD", "PGDATABASE"} {
		if os.Getenv(key) == "" {
			return Config{}, fmt.Errorf("%s is required", key)
		}
	}
	port, set := os.LookupEnv("PGPORT")
	if !set {
		port = "5432"
	}
	for _, digit := range port {
		if digit < '0' || digit > '9' {
			return Config{}, errors.New("PGPORT must be an integer from 1 to 65535")
		}
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return Config{}, errors.New("PGPORT must be an integer from 1 to 65535")
	}
	sslmode, set := os.LookupEnv("PGSSLMODE")
	if !set {
		sslmode = "require"
	}
	switch sslmode {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
	default:
		return Config{}, errors.New("PGSSLMODE must be disable, allow, prefer, require, verify-ca, or verify-full")
	}
	databaseURL := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(os.Getenv("PGUSER"), os.Getenv("PGPASSWORD")),
		Host:     net.JoinHostPort(os.Getenv("PGHOST"), strconv.Itoa(number)),
		Path:     "/" + os.Getenv("PGDATABASE"),
		RawQuery: url.Values{"sslmode": {sslmode}}.Encode(),
	}

	return Config{DatabaseURL: databaseURL.String(), AdminToken: os.Getenv("ADMIN_TOKEN")}, nil
}
