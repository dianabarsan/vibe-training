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
	s, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return s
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

func mustUpsert(t *testing.T, s *store.Store, a store.Activity) bool {
	t.Helper()
	changed, err := s.UpsertActivity(t.Context(), a)
	if err != nil {
		t.Fatalf("UpsertActivity(%d): %v", a.ID, err)
	}
	return changed
}
