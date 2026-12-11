// Package migrations applies embedded, versioned SQL to an already-open database.
package migrations

import (
	"context"
	"database/sql"
	"embed"

	"github.com/pressly/goose/v3"
)

//go:embed *.sql
var files embed.FS

// Apply applies pending migrations without opening or owning the database connection.
func Apply(db *sql.DB) error {
	provider, err := goose.NewProvider(goose.DialectPostgres, db, files)
	if err != nil {
		return err
	}
	_, err = provider.Up(context.Background())

	return err
}
