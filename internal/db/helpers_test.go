package db_test

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
	"github.com/dianabarsan/vibe-training/internal/errorlog"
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

func run(id int64, day string) db.Activity {
	start, err := time.Parse(time.DateOnly, day)
	if err != nil {
		panic(err) // a typo in a test literal
	}
	return db.Activity{
		ID:         id,
		StartLocal: start.Add(7 * time.Hour),
		Day:        day,
		TypeKey:    "running",
		Name:       "Morning Run",
		DistanceM:  10000,
		DurationS:  3000,
		AvgHR:      150,
		Raw:        json.RawMessage(`{"activityId":1}`),
	}
}

func mustUpsert(t *testing.T, database *db.DB, activity db.Activity) bool {
	t.Helper()
	changed, err := database.UpsertActivity(t.Context(), activity)
	if err != nil {
		t.Fatalf("UpsertActivity(%d): %v", activity.ID, err)
	}
	return changed
}

// testZone is a fixed zone that is not UTC, so tests notice a missing
// conversion to local time.
func testZone() *time.Location {
	return time.FixedZone("test", 2*3600)
}

func recordError(t *testing.T, database *db.DB, entry errorlog.Error) int64 {
	t.Helper()
	id, err := errorlog.Add(t.Context(), database.SQL(), entry)
	if err != nil {
		t.Fatalf("errorlog.Add: %v", err)
	}
	return id
}

func listErrors(t *testing.T, database *db.DB, errorType string, limit int) []errorlog.Error {
	t.Helper()
	got, err := errorlog.Recent(t.Context(), database.SQL(), errorType, limit)
	if err != nil {
		t.Fatalf("errorlog.Recent(%q, %d): %v", errorType, limit, err)
	}
	return got
}
