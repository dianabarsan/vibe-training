package db

import (
	"path/filepath"
	"testing"
	"time"
)

// The fault tests (*_internal_test.go) reach into the database to break it
// in ways the public API can't, so the error paths are known to report
// failures instead of hiding them.

func openTestStore(t *testing.T) *DB {
	t.Helper()
	database, err := Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), time.FixedZone("test", 2*3600))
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

func execSQL(t *testing.T, database *DB, query string) {
	t.Helper()
	if _, err := database.conn.ExecContext(t.Context(), query); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}
