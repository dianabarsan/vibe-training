package db_test

import (
	"testing"
	"time"

	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestUpsertActivityReportsChanges(t *testing.T) {
	database := openStore(t)
	activity := run(1, "2026-12-01")

	steps := []struct {
		name   string
		edit   func(*db.Activity)
		change bool
	}{
		{"new activity is a change", func(*db.Activity) {}, true},
		{"same activity is not a change", func(*db.Activity) {}, false},
		{"new name only is not a change", func(activity *db.Activity) { activity.Name = "Renamed" }, false},
		{"new heart rate only is not a change", func(activity *db.Activity) { activity.AvgHR = 151 }, false},
		{"distance changed", func(activity *db.Activity) { activity.DistanceM = 10100 }, true},
		{"duration changed", func(activity *db.Activity) { activity.DurationS = 3100 }, true},
		{"type changed", func(activity *db.Activity) { activity.TypeKey = "trail_running" }, true},
	}
	for _, step := range steps {
		step.edit(&activity)
		if got := mustUpsert(t, database, activity); got != step.change {
			t.Errorf("%s: changed = %v, want %v", step.name, got, step.change)
		}
	}

	got, err := database.LatestActivities(t.Context(), 10)
	if err != nil {
		t.Fatalf("LatestActivities: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d activities, want 1", len(got))
	}
	if got[0].Name != "Renamed" || got[0].AvgHR != 151 {
		t.Errorf("non-change fields not stored: %+v", got[0])
	}
}

func TestUpsertActivityChangeResetsSplits(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	first := run(1, "2026-12-01")
	second := run(2, "2026-12-02")
	mustUpsert(t, database, first)
	mustUpsert(t, database, second)
	if err := database.ReplaceSplits(ctx, first.ID, []db.Split{{Index: 0, DistanceM: 1000}}); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := database.MarkNoSplits(ctx, second.ID); err != nil {
		t.Fatalf("MarkNoSplits: %v", err)
	}

	mustUpsert(t, database, first) // unchanged: splits kept
	if splits, err := database.Splits(ctx, first.ID); err != nil || len(splits) != 1 {
		t.Fatalf("unchanged upsert: splits = %v, %v; want 1 split", splits, err)
	}

	first.DistanceM = 10500
	second.DurationS = 3333
	mustUpsert(t, database, first)
	mustUpsert(t, database, second)
	if splits, err := database.Splits(ctx, first.ID); err != nil || len(splits) != 0 {
		t.Errorf("changed upsert: splits = %v, %v; want none", splits, err)
	}
	ids, err := database.RunsNeedingSplits(ctx, 10)
	if err != nil {
		t.Fatalf("RunsNeedingSplits: %v", err)
	}
	if len(ids) != 2 {
		t.Errorf("RunsNeedingSplits = %v, want both changed runs", ids)
	}
}

func TestStartLocalRoundTrip(t *testing.T) {
	database := openStore(t)
	zone := time.FixedZone("EET", 2*60*60)
	activity := run(1, "2026-12-01")
	activity.StartLocal = time.Date(2026, 12, 1, 23, 30, 15, 0, zone)
	mustUpsert(t, database, activity)

	got, err := database.LatestActivities(t.Context(), 1)
	if err != nil {
		t.Fatalf("LatestActivities: %v", err)
	}
	if !got[0].StartLocal.Equal(activity.StartLocal) {
		t.Errorf("StartLocal = %v, want %v", got[0].StartLocal, activity.StartLocal)
	}
	if got[0].StartLocal.Hour() != 23 {
		t.Errorf("wall clock lost: hour = %d, want 23", got[0].StartLocal.Hour())
	}
}

func TestLatestActivitiesNewestFirst(t *testing.T) {
	database := openStore(t)
	for index, day := range []string{"2026-11-30", "2026-12-02", "2026-12-01"} {
		mustUpsert(t, database, run(int64(index+1), day))
	}

	got, err := database.LatestActivities(t.Context(), 2)
	if err != nil {
		t.Fatalf("LatestActivities: %v", err)
	}
	want := []string{"2026-12-02", "2026-12-01"}
	if len(got) != len(want) {
		t.Fatalf("got %d activities, want %d", len(got), len(want))
	}
	for index, activity := range got {
		if activity.Day != want[index] {
			t.Errorf("activity %d day = %s, want %s", index, activity.Day, want[index])
		}
		if activity.Raw != nil {
			t.Errorf("activity %d has Raw, want nil", index)
		}
		if activity.TypeKey != "running" || activity.Name != "Morning Run" || activity.DistanceM != 10000 || activity.DurationS != 3000 {
			t.Errorf("activity %d fields = %+v", index, activity)
		}
	}
}

func TestActivityCounts(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()

	counts, err := database.ActivityCounts(ctx)
	if err != nil || len(counts) != 0 {
		t.Fatalf("empty store: ActivityCounts = %v, %v; want empty", counts, err)
	}

	mustUpsert(t, database, run(1, "2026-12-01"))
	mustUpsert(t, database, run(2, "2026-11-15"))
	strength := run(3, "2026-12-02")
	strength.TypeKey = "strength_training"
	mustUpsert(t, database, strength)

	counts, err = database.ActivityCounts(ctx)
	if err != nil {
		t.Fatalf("ActivityCounts: %v", err)
	}
	if counts["running"] != 2 || counts["strength_training"] != 1 || len(counts) != 2 {
		t.Errorf("ActivityCounts = %v", counts)
	}
}

// storedIDs returns the ids of the stored activities.
func storedIDs(t *testing.T, database *db.DB) map[int64]bool {
	t.Helper()
	activities, err := database.LatestActivities(t.Context(), 10)
	if err != nil {
		t.Fatalf("LatestActivities: %v", err)
	}
	ids := map[int64]bool{}
	for _, activity := range activities {
		ids[activity.ID] = true
	}
	return ids
}

func TestDeleteActivitiesNotIn(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	for id, day := range map[int64]string{1: "2026-12-01", 2: "2026-12-02", 3: "2026-12-03", 4: "2026-11-20"} {
		mustUpsert(t, database, run(id, day))
	}
	if err := database.ReplaceSplits(ctx, 3, []db.Split{{Index: 0, DistanceM: 1000}}); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	for range db.MaxAttempts {
		if _, err := database.RecordFailure(ctx, db.SplitsItem(3), "HTTP 500"); err != nil {
			t.Fatalf("RecordFailure: %v", err)
		}
	}
	deleted, err := database.DeleteActivitiesNotIn(ctx, "2026-12-01", "2026-12-03", []int64{1, 2})
	if err != nil || deleted != 1 {
		t.Errorf("DeleteActivitiesNotIn = %d, %v; want 1 deleted", deleted, err)
	}
	if count, err := database.SkippedItems(ctx); err != nil || count != 0 {
		t.Errorf("SkippedItems after delete = %d, %v; want 0 (failure cleared with the activity)", count, err)
	}
	if splits, err := database.Splits(ctx, 3); err != nil || len(splits) != 0 {
		t.Errorf("splits of deleted activity = %v, %v; want none", splits, err)
	}
	if ids := storedIDs(t, database); len(ids) != 3 || !ids[1] || !ids[2] || !ids[4] {
		t.Errorf("remaining ids = %v, want 1, 2, 4", ids)
	}
}

func TestDeleteActivitiesNotInEmptyKeep(t *testing.T) {
	database := openStore(t)
	mustUpsert(t, database, run(1, "2026-12-01"))
	mustUpsert(t, database, run(2, "2026-12-03"))

	deleted, err := database.DeleteActivitiesNotIn(t.Context(), "2026-12-01", "2026-12-03", nil)
	if err != nil {
		t.Fatalf("DeleteActivitiesNotIn: %v", err)
	}
	if deleted != 2 {
		t.Errorf("deleted = %d, want 2 (window bounds are inclusive)", deleted)
	}
}

func TestIsRun(t *testing.T) {
	tests := []struct {
		typeKey string
		want    bool
	}{
		{"running", true},
		{"trail_running", true},
		{"treadmill_running", true},
		{"track_running", true},
		{"strength_training", false},
		{"cycling", false},
		{"", false},
	}
	for _, test := range tests {
		if got := db.IsRun(test.typeKey); got != test.want {
			t.Errorf("IsRun(%q) = %v, want %v", test.typeKey, got, test.want)
		}
	}
}

func TestUpsertKeepsParentType(t *testing.T) {
	database := openStore(t)
	other := run(2, "2026-12-01")
	other.TypeKey, other.TypeID = "other", 2
	mustUpsert(t, database, other)
	activity := run(1, "2026-12-01")
	activity.TypeID, activity.ParentTypeID = 6, 1
	mustUpsert(t, database, activity)
	activity.ParentTypeID = 2
	mustUpsert(t, database, activity)

	got, err := database.Activity(t.Context(), 1)
	if err != nil {
		t.Fatalf("Activity: %v", err)
	}
	if got.TypeID != 6 || got.ParentTypeID != 2 || got.ParentTypeKey != "other" {
		t.Errorf("type = %d, parent = %d %q", got.TypeID, got.ParentTypeID, got.ParentTypeKey)
	}
}

func TestUpsertFillsParentKeyOfEarlierActivities(t *testing.T) {
	database := openStore(t)
	child := run(1, "2026-12-01")
	child.TypeKey, child.TypeID, child.ParentTypeID = "trail_running", 6, 1
	mustUpsert(t, database, child)
	parent := run(2, "2026-12-02")
	parent.TypeKey, parent.TypeID, parent.ParentTypeID = "running", 1, 17
	mustUpsert(t, database, parent)

	got, err := database.Activity(t.Context(), 1)
	if err != nil || got.ParentTypeKey != "running" {
		t.Errorf("Activity = %q, %v; want parent key running", got.ParentTypeKey, err)
	}
}

func TestUpsertKeepsFilledParentKey(t *testing.T) {
	database := openStore(t)
	child := run(1, "2026-12-01")
	child.TypeKey, child.TypeID, child.ParentTypeID = "trail_running", 6, 1
	mustUpsert(t, database, child)
	got, err := database.Activity(t.Context(), 1)
	if err != nil || got.ParentTypeKey != "" {
		t.Fatalf("Activity = %q, %v; want empty parent key", got.ParentTypeKey, err)
	}

	parent := run(2, "2026-12-02")
	parent.TypeKey, parent.TypeID = "running", 1
	mustUpsert(t, database, parent)
	renamed := run(3, "2026-12-03")
	renamed.TypeKey, renamed.TypeID = "renamed", 1
	mustUpsert(t, database, renamed)

	got, err = database.Activity(t.Context(), 1)
	if err != nil || got.ParentTypeKey != "running" {
		t.Errorf("Activity = %q, %v; want parent key running", got.ParentTypeKey, err)
	}
}
