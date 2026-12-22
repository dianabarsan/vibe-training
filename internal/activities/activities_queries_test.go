package activities_test

import (
	"context"
	"errors"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestGetCountsByType(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()

	counts, err := activities.GetCountsByType(ctx, database)
	if err != nil || len(counts) != 0 {
		t.Fatalf("empty store: Counts = %v, %v; want empty", counts, err)
	}

	mustUpsert(t, database, run(1, "2026-12-01"))
	mustUpsert(t, database, run(2, "2026-11-15"))
	strength := run(3, "2026-12-02")
	strength.TypeKey = "strength_training"
	mustUpsert(t, database, strength)

	counts, err = activities.GetCountsByType(ctx, database)
	if err != nil {
		t.Fatalf("GetCountsByType: %v", err)
	}
	if counts["running"] != 2 || counts["strength_training"] != 1 || len(counts) != 2 {
		t.Errorf("GetCountsByType = %v", counts)
	}
}

// storedIDs returns the ids of the stored activities.
func storedIDs(t *testing.T, database *db.DB) map[int64]bool {
	t.Helper()
	list, err := activities.GetLatest(t.Context(), database, 10)
	if err != nil {
		t.Fatalf("GetLatest: %v", err)
	}
	ids := map[int64]bool{}
	for _, activity := range list {
		ids[activity.ID] = true
	}
	return ids
}

func typedActivity(id int64, day, typeKey string, typeID, parentID int64) activities.Activity {
	activity := run(id, day)
	activity.TypeKey, activity.TypeID = typeKey, typeID
	activity.ParentTypeID = parentID
	return activity
}

func seedTypedActivities(t *testing.T, database *db.DB) {
	t.Helper()
	mustUpsert(t, database, typedActivity(1, "2026-12-01", "running", 1, 17))
	mustUpsert(t, database, typedActivity(2, "2026-12-02", "trail_running", 6, 1))
	mustUpsert(t, database, typedActivity(3, "2026-12-03", "treadmill_running", 18, 1))
	mustUpsert(t, database, typedActivity(4, "2026-12-04", "strength_training", 13, 29))
	mustUpsert(t, database, typedActivity(5, "2026-12-09", "running", 1, 17))
}

func activityIDs(list []activities.Activity) []int64 {
	ids := make([]int64, len(list))
	for index, activity := range list {
		ids[index] = activity.ID
	}
	return ids
}

func TestGetBetweenParentKey(t *testing.T) {
	database := openStore(t)
	seedTypedActivities(t, database)

	tests := []struct {
		name    string
		typeKey string
		want    []int64
	}{
		{"running includes its sub types", "running", []int64{1, 2, 3}},
		{"a sub type returns only itself", "trail_running", []int64{2}},
		{"empty type returns all in range", "", []int64{1, 2, 3, 4}},
		{"unknown type returns none", "swimming", nil},
	}
	for _, test := range tests {
		got, err := activities.GetBetween(t.Context(), database, "2026-12-01", "2026-12-04", test.typeKey)
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		for _, activity := range got {
			if len(activity.Raw) == 0 {
				t.Errorf("%s: activity %d has no Raw", test.name, activity.ID)
			}
		}
		ids := activityIDs(got)
		if len(ids) != len(test.want) {
			t.Errorf("%s: ids = %v, want %v", test.name, ids, test.want)
			continue
		}
		for index := range ids {
			if ids[index] != test.want[index] {
				t.Errorf("%s: ids = %v, want %v", test.name, ids, test.want)
			}
		}
	}
}

func TestActivityTypesCounts(t *testing.T) {
	database := openStore(t)
	seedTypedActivities(t, database)
	got, err := activities.GetTypes(t.Context(), database)
	if err != nil {
		t.Fatalf("GetTypes: %v", err)
	}
	if len(got) != 4 || got[0] != (activities.TypeCount{Key: "running", Count: 2}) {
		t.Errorf("GetTypes = %+v", got)
	}
	for _, typeCount := range got {
		if typeCount.Key == "trail_running" && typeCount.ParentKey != "running" {
			t.Errorf("trail_running parent = %q, want running", typeCount.ParentKey)
		}
		if typeCount.Key == "treadmill_running" && typeCount.ParentKey != "running" {
			t.Errorf("treadmill_running parent = %q, want running", typeCount.ParentKey)
		}
	}
}

func TestGetByID(t *testing.T) {
	database := openStore(t)
	seedTypedActivities(t, database)
	got, err := activities.GetByID(t.Context(), database, 2)
	if err != nil {
		t.Fatalf("Activity: %v", err)
	}
	if got.TypeKey != "trail_running" || got.ParentTypeKey != "running" || got.TypeID != 6 || got.ParentTypeID != 1 || len(got.Raw) == 0 {
		t.Errorf("Activity = %+v", got)
	}
	if _, err := activities.GetByID(t.Context(), database, 99); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("Activity(99) error = %v, want ErrNotFound", err)
	}
}

func TestActivityQueriesReturnDatabaseErrors(t *testing.T) {
	wantDatabaseErrors(t, func(ctx context.Context, database *db.DB) map[string]func() error {
		return map[string]func() error{
			"GetCountsByType": func() error { _, err := activities.GetCountsByType(ctx, database); return err },
			"GetTypes":        func() error { _, err := activities.GetTypes(ctx, database); return err },
			"GetBetween": func() error {
				_, err := activities.GetBetween(ctx, database, "2026-01-01", "2026-12-31", "")
				return err
			},
			"GetByID": func() error { _, err := activities.GetByID(ctx, database, 1); return err },
		}
	})
}
