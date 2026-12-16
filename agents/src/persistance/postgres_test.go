package persistance

import (
	"strings"
	"testing"
)

func TestInitRequiresDatabaseConnection(t *testing.T) {
	pool, err := Init("")
	if pool != nil {
		pool.Close()
		t.Fatal("expected no pool")
	}
	if err == nil || !strings.Contains(err.Error(), "database connection is required") {
		t.Fatalf("expected missing database connection error, got %v", err)
	}
}

func TestInitRejectsInvalidDatabaseURL(t *testing.T) {
	pool, err := Init("://invalid")
	if pool != nil {
		pool.Close()
		t.Fatal("expected no pool")
	}
	if err == nil {
		t.Fatal("expected invalid database connection error")
	}
}
