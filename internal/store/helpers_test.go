package store_test

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/store"
)

// openStore opens a fresh store in a temporary folder and closes it after the test.
func openStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), testZone())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return db
}

func run(id int64, day string) store.Activity {
	start, err := time.Parse(time.DateOnly, day)
	if err != nil {
		panic(err) // a typo in a test literal
	}
	return store.Activity{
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

func mustUpsert(t *testing.T, db *store.Store, activity store.Activity) bool {
	t.Helper()
	changed, err := db.UpsertActivity(t.Context(), activity)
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
