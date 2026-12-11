package persistance

import (
	"strings"
	"testing"
)

func TestInitRequiresDatabaseURL(t *testing.T) {
	pool, err := Init("")
	if pool != nil {
		pool.Close()
		t.Fatal("expected no pool")
	}
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL is required") {
		t.Fatalf("expected missing DATABASE_URL error, got %v", err)
	}
}

func TestInitRejectsInvalidDatabaseURL(t *testing.T) {
	pool, err := Init("://invalid")
	if pool != nil {
		pool.Close()
		t.Fatal("expected no pool")
	}
	if err == nil {
		t.Fatal("expected invalid DATABASE_URL error")
	}
}
