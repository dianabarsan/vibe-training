package syncer

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
)

// testZone is a fixed zone that is not UTC, so tests notice a missing
// conversion to local time.
func testZone() *time.Location { return time.FixedZone("test", 2*3600) }

// openTestDB opens a fresh database in a temporary folder and closes it after
// the test.
func openTestDB(t *testing.T) *db.DB {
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

// localTime returns the instant of day ("2026-12-18") at clock ("08:00") in
// testZone.
func localTime(t *testing.T, day, clock string) time.Time {
	t.Helper()
	moment, err := time.ParseInLocation("2006-01-02 15:04", day+" "+clock, testZone())
	if err != nil {
		t.Fatalf("localTime(%q, %q): %v", day, clock, err)
	}
	return moment
}

// mustDay parses a YYYY-MM-DD day value.
func mustDay(t *testing.T, value string) time.Time {
	t.Helper()
	day, err := parseDay(value)
	if err != nil {
		t.Fatalf("parseDay(%q): %v", value, err)
	}
	return day
}

// addErrorRow stores one sync error and returns its id.
func addErrorRow(t *testing.T, database *db.DB) int64 {
	t.Helper()
	id, err := errorlog.Add(t.Context(), database.SQL(), errorlog.Error{
		At:      localTime(t, "2026-12-18", "08:00"),
		Type:    "sync",
		Code:    "failed",
		Message: "test",
	})
	if err != nil {
		t.Fatalf("errorlog.Add: %v", err)
	}
	return id
}
