package activities_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	garminconnect "github.com/dianabarsan/garmin-training/garmin-connect"

	"github.com/dianabarsan/vibe-training/internal/activities"
	"github.com/dianabarsan/vibe-training/internal/db"
)

func TestActivityDayFromLocalStartTime(t *testing.T) {
	list := decodeActivities(
		t,
		`{
  "activityId": 1,
  "activityType": {
    "typeKey": "running"
  },
  "startTimeLocal": "2026-12-03 23:30:00",
  "startTimeGMT": "2026-12-03 21:30:00",
  "distance": 5000,
  "duration": 1500
}`,
		`{
  "activityId": 2,
  "activityType": {
    "typeKey": "strength_training"
  },
  "startTimeGMT": "2026-12-03 23:30:00",
  "duration": 1500
}`,
	)
	zone := time.FixedZone("UTC+2", 2*60*60)
	from := time.Date(2026, 12, 3, 0, 0, 0, 0, zone)

	acts, err := activities.FetchActivities(t.Context(), listGarmin{newFakeGarmin(t), list}, zone, from, from.AddDate(0, 0, 2))
	if err != nil || len(acts) != 2 {
		t.Fatalf("FetchActivities = %+v, %v", acts, err)
	}
	byID := map[int64]activities.Activity{acts[0].ID: acts[0], acts[1].ID: acts[1]}
	if activity := byID[1]; activity.Day != "2026-12-03" || activity.StartLocal.Format(time.RFC3339) != "2026-12-03T23:30:00+02:00" {
		t.Errorf("late run day %s, start %s; want Garmin's local 2026-12-03 23:30+02:00", activity.Day, activity.StartLocal)
	}
	if activity := byID[2]; activity.Day != "2026-12-04" || activity.StartLocal.Format(time.RFC3339) != "2026-12-04T01:30:00+02:00" {
		t.Errorf("activity without local time: day %s, start %s; want it in the configured zone", activity.Day, activity.StartLocal)
	}
	if activity := byID[1]; activity.DistanceM != 5000 || activity.DurationS != 1500 || activity.TypeKey != "running" || activity.AvgHR != 0 {
		t.Errorf("stored run = %+v", activity)
	}
}

// listGarmin is a fakeGarmin whose activity list is fixed.
type listGarmin struct {
	*fakeGarmin
	list []garminconnect.Activity
}

func (fake listGarmin) Activities(context.Context, time.Time, time.Time) ([]garminconnect.Activity, error) {
	return fake.list, nil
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
		if got := activities.IsRun(test.typeKey); got != test.want {
			t.Errorf("IsRun(%q) = %v, want %v", test.typeKey, got, test.want)
		}
	}
}

func TestUpsertReportsChanges(t *testing.T) {
	database := openStore(t)
	activity := run(1, "2026-12-01")

	steps := []struct {
		name   string
		edit   func(*activities.Activity)
		change bool
	}{
		{"new activity is a change", func(*activities.Activity) {}, true},
		{"same activity is not a change", func(*activities.Activity) {}, false},
		{"new name only is not a change", func(activity *activities.Activity) { activity.Name = "Renamed" }, false},
		{"new heart rate only is not a change", func(activity *activities.Activity) { activity.AvgHR = 151 }, false},
		{"distance changed", func(activity *activities.Activity) { activity.DistanceM = 10100 }, true},
		{"duration changed", func(activity *activities.Activity) { activity.DurationS = 3100 }, true},
		{"type changed", func(activity *activities.Activity) { activity.TypeKey = "trail_running" }, true},
	}
	for _, step := range steps {
		step.edit(&activity)
		if got := mustUpsert(t, database, activity); got != step.change {
			t.Errorf("%s: changed = %v, want %v", step.name, got, step.change)
		}
	}

	got, err := activities.GetLatest(t.Context(), database, 10)
	if err != nil {
		t.Fatalf("GetLatest: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d activities, want 1", len(got))
	}
	if got[0].Name != "Renamed" || got[0].AvgHR != 151 {
		t.Errorf("non-change fields not stored: %+v", got[0])
	}
}

func TestUpsertChangeResetsSplits(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	first := run(1, "2026-12-01")
	second := run(2, "2026-12-02")
	mustUpsert(t, database, first)
	mustUpsert(t, database, second)
	if err := activities.ReplaceSplits(ctx, database, first.ID, []activities.Split{{Index: 0, DistanceM: 1000}}); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	if err := activities.ReplaceSplits(ctx, database, second.ID, nil); err != nil {
		t.Fatalf("ReplaceSplits(none): %v", err)
	}

	mustUpsert(t, database, first) // unchanged: splits kept
	if splits, err := activities.GetSplits(ctx, database, first.ID); err != nil || len(splits) != 1 {
		t.Fatalf("unchanged upsert: splits = %v, %v; want 1 split", splits, err)
	}

	first.DistanceM = 10500
	second.DurationS = 3333
	mustUpsert(t, database, first)
	mustUpsert(t, database, second)
	if splits, err := activities.GetSplits(ctx, database, first.ID); err != nil || len(splits) != 0 {
		t.Errorf("changed upsert: splits = %v, %v; want none", splits, err)
	}
	if done, total, err := activities.GetSplitCounts(ctx, database); err != nil || done != 0 || total != 2 {
		t.Errorf("GetSplitCounts = %d/%d, %v; want 0/2 (both changed runs lost their splits and mark)", done, total, err)
	}
}

func TestStartLocalRoundTrip(t *testing.T) {
	database := openStore(t)
	zone := time.FixedZone("EET", 2*60*60)
	activity := run(1, "2026-12-01")
	activity.StartLocal = time.Date(2026, 12, 1, 23, 30, 15, 0, zone)
	mustUpsert(t, database, activity)

	got, err := activities.GetLatest(t.Context(), database, 1)
	if err != nil {
		t.Fatalf("GetLatest: %v", err)
	}
	if !got[0].StartLocal.Equal(activity.StartLocal) {
		t.Errorf("StartLocal = %v, want %v", got[0].StartLocal, activity.StartLocal)
	}
	if got[0].StartLocal.Hour() != 23 {
		t.Errorf("wall clock lost: hour = %d, want 23", got[0].StartLocal.Hour())
	}
}

func TestGetLatestNewestFirst(t *testing.T) {
	database := openStore(t)
	for index, day := range []string{"2026-11-30", "2026-12-02", "2026-12-01"} {
		mustUpsert(t, database, run(int64(index+1), day))
	}

	got, err := activities.GetLatest(t.Context(), database, 2)
	if err != nil {
		t.Fatalf("GetLatest: %v", err)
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

	got, err := activities.GetByID(t.Context(), database, 1)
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

	got, err := activities.GetByID(t.Context(), database, 1)
	if err != nil || got.ParentTypeKey != "running" {
		t.Errorf("Activity = %q, %v; want parent key running", got.ParentTypeKey, err)
	}
}

func TestUpsertKeepsFilledParentKey(t *testing.T) {
	database := openStore(t)
	child := run(1, "2026-12-01")
	child.TypeKey, child.TypeID, child.ParentTypeID = "trail_running", 6, 1
	mustUpsert(t, database, child)
	got, err := activities.GetByID(t.Context(), database, 1)
	if err != nil || got.ParentTypeKey != "" {
		t.Fatalf("Activity = %q, %v; want empty parent key", got.ParentTypeKey, err)
	}

	parent := run(2, "2026-12-02")
	parent.TypeKey, parent.TypeID = "running", 1
	mustUpsert(t, database, parent)
	renamed := run(3, "2026-12-03")
	renamed.TypeKey, renamed.TypeID = "renamed", 1
	mustUpsert(t, database, renamed)

	got, err = activities.GetByID(t.Context(), database, 1)
	if err != nil || got.ParentTypeKey != "running" {
		t.Errorf("Activity = %q, %v; want parent key running", got.ParentTypeKey, err)
	}
}

func TestFetchActivitiesConverts(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.addActivity(fakeActivity{ID: 7, TypeKey: "running", Day: "2026-12-02", DistanceM: 5000})
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, testZone())

	list, err := activities.FetchActivities(t.Context(), fake, testZone(), from, from.AddDate(0, 0, 3))
	if err != nil {
		t.Fatalf("FetchActivities: %v", err)
	}
	if len(list) != 1 || list[0].ID != 7 || list[0].Day != "2026-12-02" || list[0].DistanceM != 5000 {
		t.Errorf("FetchActivities = %+v, want activity 7 on 2026-12-02", list)
	}
}

func TestFetchActivitiesReturnsGarminError(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.setHook(func(context.Context, call) error { return garminconnect.ErrRateLimited })
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, testZone())

	if _, err := activities.FetchActivities(t.Context(), fake, testZone(), from, from.AddDate(0, 0, 3)); !errors.Is(err, garminconnect.ErrRateLimited) {
		t.Errorf("FetchActivities error = %v, want ErrRateLimited", err)
	}
}

func TestReplaceBetweenReportsTouched(t *testing.T) {
	database := openStore(t)
	mustUpsert(t, database, run(1, "2026-12-01"))
	mustUpsert(t, database, run(2, "2026-12-02"))
	changed := run(1, "2026-12-01")
	changed.DistanceM += 500

	touched, err := activities.ReplaceBetween(t.Context(), database, "2026-12-01", "2026-12-03", []activities.Activity{changed, run(3, "2026-12-03")})
	if err != nil {
		t.Fatalf("ReplaceBetween: %v", err)
	}
	slices.Sort(touched)
	if !slices.Equal(touched, []int64{1, 2, 3}) {
		t.Errorf("touched = %v, want [1 2 3] (changed, deleted, new)", touched)
	}
	if ids := storedIDs(t, database); !maps.Equal(ids, map[int64]bool{1: true, 3: true}) {
		t.Errorf("stored = %v, want 1 and 3", ids)
	}
}

func TestReplaceBetweenDeletesOthersInRange(t *testing.T) {
	database := openStore(t)
	ctx := t.Context()
	for id, day := range map[int64]string{1: "2026-12-01", 2: "2026-12-02", 3: "2026-12-03", 4: "2026-11-20"} {
		mustUpsert(t, database, run(id, day))
	}
	if err := activities.ReplaceSplits(ctx, database, 3, []activities.Split{{Index: 0, DistanceM: 1000}}); err != nil {
		t.Fatalf("ReplaceSplits: %v", err)
	}
	deleted, err := activities.ReplaceBetween(ctx, database, "2026-12-01", "2026-12-03", []activities.Activity{run(1, "2026-12-01"), run(2, "2026-12-02")})
	if err != nil || !slices.Equal(deleted, []int64{3}) {
		t.Errorf("ReplaceBetween touched = %v, %v; want [3] (deleted)", deleted, err)
	}
	if splits, err := activities.GetSplits(ctx, database, 3); err != nil || len(splits) != 0 {
		t.Errorf("splits of deleted activity = %v, %v; want none", splits, err)
	}
	if ids := storedIDs(t, database); len(ids) != 3 || !ids[1] || !ids[2] || !ids[4] {
		t.Errorf("remaining ids = %v, want 1, 2, 4", ids)
	}
}

func TestReplaceBetweenWithNoneEmptiesTheRange(t *testing.T) {
	database := openStore(t)
	mustUpsert(t, database, run(1, "2026-12-01"))
	mustUpsert(t, database, run(2, "2026-12-03"))

	deleted, err := activities.ReplaceBetween(t.Context(), database, "2026-12-01", "2026-12-03", nil)
	if err != nil {
		t.Fatalf("ReplaceBetween: %v", err)
	}
	if len(deleted) != 2 {
		t.Errorf("deleted = %v, want both (window bounds are inclusive)", deleted)
	}
}

func TestActivitiesReturnDatabaseErrors(t *testing.T) {
	wantDatabaseErrors(t, func(ctx context.Context, database *db.DB) map[string]func() error {
		return map[string]func() error{
			"Upsert": func() error {
				_, err := activities.Upsert(ctx, database, activities.Activity{ID: 1})
				return err
			},
			"ReplaceBetween": func() error {
				_, err := activities.ReplaceBetween(ctx, database, "2026-01-01", "2026-12-31", nil)
				return err
			},
			"GetLatest": func() error { _, err := activities.GetLatest(ctx, database, 1); return err },
		}
	})
}
