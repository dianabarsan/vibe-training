package db_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
)

// openStore opens a fresh store in a temporary folder and closes it after the test.
func openStore(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), testZone())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return database
}

// testZone is a fixed zone that is not UTC, so tests notice a missing
// conversion to local time.
func testZone() *time.Location {
	return time.FixedZone("test", 2*3600)
}
